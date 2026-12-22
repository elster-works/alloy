package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/elster-works/funkbild/server/internal/db"
)

const (
	// DefaultRequestTimeout bounds one webhook request, response body
	// included.
	DefaultRequestTimeout = 10 * time.Second
	// errorBodyMaxChars is how much of a failure response is recorded.
	errorBodyMaxChars = 200
	// maxResponseBytes caps what is read of any response. Only a Discord or
	// Fluxer message object, an error code or a retry_after is ever needed,
	// so a hostile endpoint cannot make the server buffer an unbounded body.
	maxResponseBytes = 64 << 10
	// unknownMessageCode is the Discord/Fluxer error for an edited message
	// that no longer exists.
	unknownMessageCode = 10008
)

var messageIDPattern = regexp.MustCompile(`^\d+$`)

// errRedirect is what the client's redirect policy returns.
var errRedirect = errors.New("endpoint redirected; redirects are not followed")

// Target is where one message goes.
type Target struct {
	Provider string
	URL      string
	// Secret signs generic deliveries; "" means unsigned.
	Secret string
}

// Message is one delivery.
type Message struct {
	DeliveryID string
	// Event is "clip.published" or "test".
	Event string
	// Content is what Discord and Fluxer post as the message.
	Content string
	// Body is what a generic endpoint receives as JSON.
	Body any
	// MessageID, for message providers, edits that message instead of
	// posting a new one. Generic endpoints always receive a new post.
	MessageID string
}

// Result is the outcome of one send. It is a value rather than an error:
// the admin test reports it verbatim, and the delivery worker records it
// before deciding whether to retry.
type Result struct {
	OK bool
	// Status is the HTTP status, or 0 when no response arrived (network
	// error, timeout, redirect).
	Status int
	// MessageID is the posted or edited message, for message providers.
	MessageID string
	// Error describes a failure.
	Error string
	// RetryAfter is the wait the endpoint asked for; valid when
	// HasRetryAfter.
	RetryAfter    time.Duration
	HasRetryAfter bool
}

// StatusPtr is Status as a nullable column value.
func (r Result) StatusPtr() *int {
	if r.Status == 0 {
		return nil
	}
	status := r.Status
	return &status
}

// hold is how long this answer closes its endpoint to every delivery: the wait
// it named, or backoff for a 429 that named none. Zero closes nothing.
func (r Result) hold(backoff time.Duration) time.Duration {
	switch {
	case r.OK:
		return 0
	case r.HasRetryAfter:
		return min(maxRetryAfter, max(minRetryAfter, r.RetryAfter))
	case r.Status == http.StatusTooManyRequests:
		return backoff
	}
	return 0
}

// Sender delivers webhook requests. It is safe for concurrent use.
type Sender struct {
	client  *http.Client
	timeout time.Duration
	now     func() time.Time
}

// NewSender builds a sender whose requests time out after timeout (zero
// means DefaultRequestTimeout).
//
// Destinations are not restricted by address: webhook URLs are admin
// configuration and posting to a service on the same host or LAN is a
// supported setup (see URLProblem). What is enforced on every request, so
// that neither a redirect nor a stored URL can bypass it: only http and https
// are dialled, redirects are never followed (a webhook endpoint that
// redirects is misconfigured or hostile, and following it would hand the
// signature to an unintended host), no proxy from the environment is used,
// and the response read is bounded in time and size.
func NewSender(timeout time.Duration, now func() time.Time) *Sender {
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	if now == nil {
		now = time.Now
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   timeout,
		ExpectContinueTimeout: time.Second,
	}
	return &Sender{
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errRedirect
			},
		},
		timeout: timeout,
		now:     now,
	}
}

// Send delivers one message to one webhook.
//
// Only the request timeout bounds the call, not ctx's cancellation by a
// shutdown: a cancelled request could not tell whether the receiver got the
// message, and Discord has no delivery id to deduplicate a resend on.
func (s *Sender) Send(ctx context.Context, target Target, msg Message) Result {
	ctx = context.WithoutCancel(ctx)
	messageProvider := isMessageProvider(target.Provider)

	var body []byte
	var err error
	if messageProvider {
		body, err = marshal(struct {
			Content string `json:"content"`
		}{msg.Content})
	} else {
		body, err = marshal(msg.Body)
	}
	if err != nil {
		return Result{Error: fmt.Sprintf("Could not encode webhook body: %v", err)}
	}

	endpoint := parseAbsolute(target.URL)
	if endpoint == nil || !isHTTPURL(target.URL) {
		return Result{Error: "Webhook URL is not an http:// or https:// URL"}
	}
	editing := messageProvider && msg.MessageID != ""
	method := http.MethodPost
	if editing {
		method = http.MethodPatch
		threadID := endpoint.Query().Get("thread_id")
		endpoint = endpoint.JoinPath("messages", msg.MessageID)
		endpoint.RawQuery = ""
		if threadID != "" {
			endpoint.RawQuery = url.Values{"thread_id": {threadID}}.Encode()
		}
	} else if messageProvider {
		query := endpoint.Query()
		query.Set("wait", "true")
		endpoint.RawQuery = query.Encode()
	}

	reqCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return Result{Error: "Webhook request failed: invalid URL"}
	}
	req.Header.Set("Content-Type", "application/json")
	if target.Provider == ProviderGeneric {
		req.Header.Set(EventHeader, msg.Event)
		req.Header.Set(DeliveryHeader, msg.DeliveryID)
		if target.Secret != "" {
			req.Header.Set(SignatureHeader, Sign(body, target.Secret))
		}
	}

	res, err := s.client.Do(req)
	if err != nil {
		return Result{Error: requestError(reqCtx, err, s.timeout)}
	}
	defer res.Body.Close()
	// A body that fails mid-read counts as unreadable, not as a failed
	// request: the status line already arrived.
	data, readErr := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if readErr != nil {
		data = nil
	}

	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if messageProvider {
			if id := messageIDOf(data); id != "" {
				return Result{OK: true, Status: res.StatusCode, MessageID: id}
			}
			// A successful post with an unreadable response must not be
			// reposted.
			if editing {
				return Result{OK: true, Status: res.StatusCode, MessageID: msg.MessageID}
			}
		}
		return Result{OK: true, Status: res.StatusCode}
	}

	if editing && res.StatusCode == http.StatusNotFound {
		// Only Unknown Message permits a replacement. Missing webhooks,
		// permission errors and temporary failures follow the normal
		// delivery retries.
		var apiErr struct {
			Code *float64 `json:"code"`
		}
		if json.Unmarshal(data, &apiErr) == nil && apiErr.Code != nil && *apiErr.Code == unknownMessageCode {
			msg.MessageID = ""
			return s.Send(ctx, target, msg)
		}
	}

	detail := string(data)
	result := Result{Status: res.StatusCode}
	if detail != "" {
		result.Error = strconv.Itoa(res.StatusCode) + ": " + db.CleanText(detail, errorBodyMaxChars)
	} else {
		result.Error = "Endpoint responded " + strconv.Itoa(res.StatusCode)
	}
	result.RetryAfter, result.HasRetryAfter = retryAfter(res.Header.Get("Retry-After"), data, s.now())
	return result
}

// Sign is the X-Funkbild-Signature value: HMAC-SHA256 over the exact bytes that
// go on the wire, so a receiver can verify without re-serialising (and
// re-ordering) the JSON.
func Sign(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// marshal encodes like JSON.stringify: no HTML escaping, no trailing
// newline.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// requestError describes a request that got no response. It never includes
// the URL: Discord and Fluxer URLs carry their token, and the message is
// shown to admins as lastDeliveryError.
func requestError(ctx context.Context, err error, timeout time.Duration) string {
	if errors.Is(err, errRedirect) {
		return "Webhook request failed: " + errRedirect.Error()
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "Webhook request timed out after " + timeout.String()
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return "Webhook request failed: " + err.Error()
}

// messageIDOf reads the id of a Discord/Fluxer message object.
func messageIDOf(data []byte) string {
	var message struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(data, &message) != nil || len(message.ID) == 0 {
		return ""
	}
	var id string
	if json.Unmarshal(message.ID, &id) != nil || !messageIDPattern.MatchString(id) {
		return ""
	}
	return id
}

// retryAfter is the Retry-After header as seconds or an HTTP date, else the
// JSON body's retry_after seconds (Discord and Fluxer report a rate limit
// there, as fractional seconds). ok is false when the endpoint named no wait.
func retryAfter(header string, body []byte, now time.Time) (time.Duration, bool) {
	if header = strings.TrimSpace(header); header != "" {
		if seconds, err := strconv.ParseFloat(header, 64); err == nil && !math.IsInf(seconds, 0) && !math.IsNaN(seconds) && seconds >= 0 {
			return secondsDuration(seconds), true
		}
		if until, err := http.ParseTime(header); err == nil {
			return max(0, until.Sub(now)), true
		}
	}
	var parsed struct {
		RetryAfter *float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &parsed) == nil && parsed.RetryAfter != nil && *parsed.RetryAfter >= 0 {
		return secondsDuration(*parsed.RetryAfter), true
	}
	return 0, false
}

// secondsDuration converts without overflowing; the worker clamps the
// result to minutes anyway.
func secondsDuration(seconds float64) time.Duration {
	const ceiling = 24 * time.Hour
	if seconds >= ceiling.Seconds() {
		return ceiling
	}
	return time.Duration(seconds * float64(time.Second))
}
