// Package ml calls alloy-ml, the game classifier behind upload-time game
// identification. The contract is section 4 of machine-learning/SPEC.md.
//
// Everything the service answers is untrusted: responses are bounded in
// size, checked for shape, and the strings that reach an admin are cleaned
// and cut to length.
package ml

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/zekurio/alloy/server/internal/httpx"
)

const (
	predictTopK     = 5
	predictMinScore = 0.05
	// An answer with predictTopK predictions is a few KiB; the limit only
	// keeps a misbehaving service from filling memory.
	maxResponseBytes = 1 << 20
	// A model's status is well under a KiB.
	maxStatusBytes = 64 << 10
	// How much of an error response is read, and how much of it is kept for
	// the log.
	maxErrorBodyBytes   = 4 << 10
	maxErrorDetailBytes = 512

	defaultPrepareTimeout = 5 * time.Second

	// Lengths, in characters, of the service's strings that reach an admin.
	maxVersionLength   = 64
	maxModelNameLength = 200
	maxReasonLength    = 300
)

// Messages of an *Error.
const (
	msgUnavailable = "Game identification service is unavailable"
	msgTimedOut    = "Game identification service timed out"
	msgUnexpected  = "Game identification service returned an unexpected response"
	msgInvalidJSON = "Game identification service returned invalid JSON"
)

// Error is a failed alloy-ml call. Message is safe to show a client; the
// cause carries the detail for the log.
type Error struct {
	Message string
	// Status is the HTTP status of the response the failure came from, or 0
	// when there was no usable response (network failure, timeout).
	Status int
	// Unavailable marks failures that mean "the classifier cannot be used
	// right now" (503) rather than "it answered something unusable" (502).
	Unavailable bool
	// Detail is the service's own explanation of an error response, the
	// `detail` string of its JSON body, cleaned and cut to length; "" when
	// it gave none. Unlike Message these are the service's words.
	Detail string
	cause  error
}

func (e *Error) Error() string {
	if e.cause != nil {
		return e.Message + ": " + e.cause.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error { return e.cause }

// HTTPError is the API error a handler returns for this failure:
// 503 upstream_unavailable or 502 upstream_error.
func (e *Error) HTTPError() *httpx.Error {
	if e.Unavailable {
		return httpx.NewError(http.StatusServiceUnavailable, "upstream_unavailable", e.Message).WithCause(e.cause)
	}
	return httpx.NewError(http.StatusBadGateway, "upstream_error", e.Message).WithCause(e.cause)
}

// HTTPError maps err to its API error when it is an alloy-ml failure and
// returns it unchanged otherwise.
func HTTPError(err error) error {
	var upstream *Error
	if errors.As(err, &upstream) {
		return upstream.HTTPError()
	}
	return err
}

// newError classifies a failure. No response and a 5xx are outages from the
// caller's point of view; anything else the service answered is an upstream
// error.
func newError(status int, cause error, message string) *Error {
	return &Error{Message: message, Status: status, Unavailable: status == 0 || status >= 500, cause: cause}
}

// Frame is one image of the clip to classify.
type Frame struct {
	Data []byte
	// ContentType is image/jpeg, image/png or image/webp.
	ContentType string
}

// Prediction is one game the classifier recognises in the frames.
type Prediction struct {
	// Slug is the model's label, unique within the model.
	Slug string
	Name string
	// SteamAppID is nil for games that are not on Steam.
	SteamAppID *int64
	// Score is the calibrated probability, 0 to 1.
	Score   float64
	Aliases []string
}

// Classification is the classifier's answer for one set of frames.
type Classification struct {
	ModelName string
	// IsOutOfDistribution is set when the frames look like none of the games
	// the model knows.
	IsOutOfDistribution bool
	// Predictions are ordered best first.
	Predictions []Prediction
}

// Options configures a Client.
type Options struct {
	// PredictTimeout bounds one classification, from connecting to the end
	// of the body.
	PredictTimeout time.Duration
	// PrepareTimeout bounds one PrepareModel call the same way; 5 s when
	// zero.
	PrepareTimeout time.Duration
}

// Client calls alloy-ml. The service's URL and the model are arguments of
// each call, not of the client, because both are admin settings that change
// while the server runs. One client serves the whole process, so its
// connections are reused from request to request and survive a settings
// change. It is safe for concurrent use.
type Client struct {
	predictTimeout time.Duration
	prepareTimeout time.Duration
	http           *http.Client
}

// NewClient builds a client.
func NewClient(opts Options) *Client {
	if opts.PrepareTimeout == 0 {
		opts.PrepareTimeout = defaultPrepareTimeout
	}
	return &Client{
		predictTimeout: opts.PredictTimeout,
		prepareTimeout: opts.PrepareTimeout,
		http: &http.Client{
			// A redirect is not part of the contract, and following one
			// would send the frames to wherever it points.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// endpoint joins the service's base URL and an absolute path.
func endpoint(baseURL, path string) string {
	return strings.TrimRight(baseURL, "/") + path
}

// Predict asks the service at baseURL to classify frames as one clip with
// model: the service averages over them. Every failure is an *Error.
func (c *Client) Predict(ctx context.Context, baseURL, model string, frames []Frame) (*Classification, error) {
	ctx, cancel := context.WithTimeout(ctx, c.predictTimeout)
	defer cancel()

	body := predictBody(model, frames)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint(baseURL, "/predict"), body.reader())
	if err != nil {
		return nil, newError(0, err, msgUnavailable)
	}
	req.ContentLength = body.size
	// The frames are held in memory, so the transport may replay the body
	// when a kept-alive connection turns out to be closed.
	req.GetBody = func() (io.ReadCloser, error) { return body.reader(), nil }
	req.Header.Set("Content-Type", body.contentType)
	req.Header.Set("Accept", "application/json")

	status, data, err := c.exchange(req, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	var decoded predictResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, decodeError(status, err)
	}
	classification, err := decoded.classification()
	if err != nil {
		return nil, newError(status, err, msgUnexpected)
	}
	return classification, nil
}

// exchange sends req and returns the status and body of a 2xx answer no
// larger than limit. Every failure is an *Error.
func (c *Client) exchange(req *http.Request, limit int) (int, []byte, error) {
	res, err := c.http.Do(req)
	if err != nil {
		if isTimeout(err) {
			return 0, nil, newError(0, err, msgTimedOut)
		}
		return 0, nil, newError(0, err, msgUnavailable)
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBodyBytes))
		var cause error
		if text := strings.TrimSpace(string(body)); text != "" {
			cause = errors.New(text[:min(len(text), maxErrorDetailBytes)])
		}
		failure := newError(res.StatusCode, cause, "Game identification service responded "+strconv.Itoa(res.StatusCode))
		failure.Detail = errorDetail(body)
		return 0, nil, failure
	}

	data, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	switch {
	case err != nil && isTimeout(err):
		// A stalled body is a timeout like a stalled connect.
		return 0, nil, newError(0, err, msgTimedOut)
	case err != nil:
		return 0, nil, newError(0, err, msgUnavailable)
	case len(data) > limit:
		return 0, nil, newError(res.StatusCode, errors.New("response exceeds the size limit"), msgUnexpected)
	}
	return res.StatusCode, data, nil
}

// errorDetail returns the `detail` string of an error body shaped like
// {"detail": "..."}, or "". A validation error's detail is a list, which is
// for the log only.
func errorDetail(body []byte) string {
	var decoded struct {
		Detail json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(body, &decoded) != nil {
		return ""
	}
	return clean(optionalString(decoded.Detail), maxReasonLength)
}

// decodeError tells a body that is not JSON from JSON of the wrong shape.
func decodeError(status int, err error) *Error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return newError(status, err, msgUnexpected)
	}
	return newError(status, err, msgInvalidJSON)
}

// requestBody is a multipart body kept as the byte slices it is made of, so
// the frames are sent without being copied into one buffer.
type requestBody struct {
	segments    [][]byte
	size        int64
	contentType string
}

func (b *requestBody) reader() io.ReadCloser {
	readers := make([]io.Reader, len(b.segments))
	for i, segment := range b.segments {
		readers[i] = bytes.NewReader(segment)
	}
	return io.NopCloser(io.MultiReader(readers...))
}

func (b *requestBody) add(segment []byte) {
	b.segments = append(b.segments, segment)
	b.size += int64(len(segment))
}

// predictBody builds the form: the `entries` JSON, then every frame under
// `images`.
func predictBody(model string, frames []Frame) *requestBody {
	type options struct {
		TopK     int     `json:"topK"`
		MinScore float64 `json:"minScore"`
	}
	type detection struct {
		ModelName string  `json:"modelName"`
		Options   options `json:"options"`
	}
	type task struct {
		Detection detection `json:"detection"`
	}
	entries, _ := json.Marshal(map[string]task{"game-classification": {Detection: detection{
		ModelName: model,
		Options:   options{TopK: predictTopK, MinScore: predictMinScore},
	}}})

	// Writes to a bytes.Buffer cannot fail, so the writer's errors are not
	// checked. The buffer is cut after each part header and the frame's own
	// bytes take the place of the part body.
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	body := &requestBody{contentType: form.FormDataContentType()}
	form.WriteField("entries", string(entries)) //nolint:errcheck
	for i, frame := range frames {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", multipart.FileContentDisposition("images", frameName(i, frame.ContentType)))
		header.Set("Content-Type", frame.ContentType)
		form.CreatePart(header) //nolint:errcheck
		body.add(bytes.Clone(buf.Bytes()))
		body.add(frame.Data)
		buf.Reset()
	}
	form.Close() //nolint:errcheck
	body.add(buf.Bytes())
	return body
}

// frameName gives a frame a file name; without one the service does not
// read the part as a file.
func frameName(index int, contentType string) string {
	extension := ".jpg"
	switch contentType {
	case "image/png":
		extension = ".png"
	case "image/webp":
		extension = ".webp"
	}
	return "frame-" + strconv.Itoa(index+1) + extension
}

// Wire shapes of the /predict response. Pointers tell a missing field from
// a zero value.

type predictResponse struct {
	GameClassification *classificationJSON `json:"game-classification"`
}

type classificationJSON struct {
	ModelName           *string           `json:"modelName"`
	FramesProcessed     *int64            `json:"framesProcessed"`
	IsOutOfDistribution *bool             `json:"isOutOfDistribution"`
	OODScore            *float64          `json:"oodScore"`
	Predictions         *[]predictionJSON `json:"predictions"`
}

type predictionJSON struct {
	Slug       *string  `json:"slug"`
	Name       *string  `json:"name"`
	SteamAppID *int64   `json:"steamAppId"`
	Score      *float64 `json:"score"`
	Aliases    []string `json:"aliases"`
}

// classification checks that the response has the contract's shape and
// converts it.
func (r predictResponse) classification() (*Classification, error) {
	c := r.GameClassification
	switch {
	case c == nil:
		return nil, errors.New("game-classification is missing")
	case c.ModelName == nil:
		return nil, errors.New("modelName is missing")
	case c.FramesProcessed == nil || *c.FramesProcessed < 0:
		return nil, errors.New("framesProcessed is missing or negative")
	case c.IsOutOfDistribution == nil:
		return nil, errors.New("isOutOfDistribution is missing")
	case c.OODScore == nil:
		return nil, errors.New("oodScore is missing")
	case c.Predictions == nil:
		return nil, errors.New("predictions is missing")
	}
	out := &Classification{
		ModelName:           *c.ModelName,
		IsOutOfDistribution: *c.IsOutOfDistribution,
		Predictions:         make([]Prediction, len(*c.Predictions)),
	}
	for i, p := range *c.Predictions {
		switch {
		case p.Slug == nil:
			return nil, fmt.Errorf("predictions.%d.slug is missing", i)
		case p.Name == nil:
			return nil, fmt.Errorf("predictions.%d.name is missing", i)
		case p.Score == nil || *p.Score < 0 || *p.Score > 1:
			return nil, fmt.Errorf("predictions.%d.score is missing or not between 0 and 1", i)
		}
		out.Predictions[i] = Prediction{
			Slug: *p.Slug, Name: *p.Name, SteamAppID: p.SteamAppID, Score: *p.Score, Aliases: p.Aliases,
		}
	}
	return out, nil
}

// States of a model, as the service reports them.
const (
	// ModelLoaded: in memory, ready to classify.
	ModelLoaded = "loaded"
	// ModelCached: on the service's disk, loaded on first use.
	ModelCached = "cached"
	// ModelDownloading: being fetched in the background.
	ModelDownloading = "downloading"
	// ModelFailed: the service cannot provide the model.
	ModelFailed = "failed"
)

// ModelStatus is the service's answer to PrepareModel.
type ModelStatus struct {
	// ServiceVersion is alloy-ml's version, or "" when it gave none.
	ServiceVersion string
	// State is one of the Model* constants.
	State string
	// Reason is the service's sentence on why the model failed, or "" when
	// it gave none.
	Reason string
	// Info is the model's own description, or nil when the service sent
	// none it could have read from a bundle.
	Info *ModelInfo
}

// ModelInfo is what a model bundle says about itself.
type ModelInfo struct {
	// Name is the bundle's own name, not necessarily the one it was asked
	// for by.
	Name string
	// Classes is how many games the model tells apart, at least 1.
	Classes int
	// TrainedAt is nil when the bundle gives no usable timestamp.
	TrainedAt *time.Time
}

// PrepareModel asks the service at baseURL whether it can serve model, which
// also makes it start downloading a model it does not have. The service
// answers at once, whatever the model's state. Every failure is an *Error.
func (c *Client) PrepareModel(ctx context.Context, baseURL, model string) (*ModelStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, c.prepareTimeout)
	defer cancel()

	payload, _ := json.Marshal(map[string]string{"modelName": model})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint(baseURL, "/models/prepare"), bytes.NewReader(payload))
	if err != nil {
		return nil, newError(0, err, msgUnavailable)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	status, data, err := c.exchange(req, maxStatusBytes)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, newError(status, nil, "Game identification service responded "+strconv.Itoa(status))
	}
	var decoded prepareResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, decodeError(status, err)
	}
	out := &ModelStatus{
		ServiceVersion: clean(optionalString(decoded.Version), maxVersionLength),
		State:          optionalString(decoded.State),
	}
	switch out.State {
	case ModelLoaded, ModelCached:
		out.Info = decoded.modelInfo()
	case ModelDownloading:
	case ModelFailed:
		out.Reason = clean(optionalString(decoded.Error), maxReasonLength)
	default:
		return nil, newError(status, errors.New("state is missing or unknown"), msgUnexpected)
	}
	return out, nil
}

// prepareResponse is the wire shape of the /models/prepare response. Only
// the state decides whether the answer is usable, so the other fields are
// decoded one by one and a malformed one counts as absent.
type prepareResponse struct {
	Version json.RawMessage `json:"version"`
	State   json.RawMessage `json:"state"`
	Error   json.RawMessage `json:"error"`
	Config  json.RawMessage `json:"config"`
}

// modelInfo reads the bundle's description. It needs a name and a class
// count; without them there is nothing to describe.
func (r prepareResponse) modelInfo() *ModelInfo {
	var config struct {
		ModelName  *string         `json:"modelName"`
		NumClasses *int64          `json:"numClasses"`
		TrainedAt  json.RawMessage `json:"trainedAt"`
	}
	if len(r.Config) == 0 || json.Unmarshal(r.Config, &config) != nil || config.ModelName == nil || config.NumClasses == nil {
		return nil
	}
	name := clean(*config.ModelName, maxModelNameLength)
	if name == "" || *config.NumClasses < 1 || *config.NumClasses > math.MaxInt32 {
		return nil
	}
	return &ModelInfo{Name: name, Classes: int(*config.NumClasses), TrainedAt: timestamp(optionalString(config.TrainedAt))}
}

// timestamp parses an RFC 3339 timestamp. Anything else is nil, and so is a
// time whose UTC year no longer fits the format's four digits.
func timestamp(raw string) *time.Time {
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil
	}
	parsed = parsed.UTC()
	if year := parsed.Year(); year < 0 || year > 9999 {
		return nil
	}
	return &parsed
}

// optionalString decodes a JSON string; absent, null and any other type
// are "".
func optionalString(raw json.RawMessage) string {
	var out string
	if len(raw) == 0 || json.Unmarshal(raw, &out) != nil {
		return ""
	}
	return out
}

// clean makes one of the service's strings fit to show: runs of whitespace
// become one space, unprintable characters go, and what is left is cut to
// max characters.
func clean(text string, max int) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsPrint(r):
			return r
		}
		return -1
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max-1]) + "…"
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
