// Package webhooksapi serves the admin operations under /admin/webhooks:
// listing, adding, editing, deleting and testing outgoing webhooks.
package webhooksapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/webhooks"
)

// Deps lists what the handlers need.
type Deps struct {
	Sessions *auth.Sessions
	Webhooks *webhooks.Service
}

// API is the handler set.
type API struct {
	sessions *auth.Sessions
	webhooks *webhooks.Service
}

// New builds the handlers.
func New(d Deps) *API {
	return &API{sessions: d.Sessions, webhooks: d.Webhooks}
}

// Register adds the operations to r.
func (a *API) Register(r *httpx.Router) {
	admin := httpx.Use(a.sessions.RequireAdmin())
	r.Handle("listAdminWebhooks", "GET", "/admin/webhooks", a.list, admin)
	r.Handle("createAdminWebhook", "POST", "/admin/webhooks", a.create, admin)
	r.Handle("updateAdminWebhook", "PATCH", "/admin/webhooks/{webhookId}", a.update, admin)
	r.Handle("deleteAdminWebhook", "DELETE", "/admin/webhooks/{webhookId}", a.delete, admin)
	r.Handle("testAdminWebhook", "POST", "/admin/webhooks/{webhookId}/test", a.test, admin)
}

// adminWebhook is the AdminWebhook schema. Credentials never round-trip:
// the secret is reported only as secretSet and message provider URLs are
// token-masked.
type adminWebhook struct {
	ID                  string      `json:"id"`
	Name                string      `json:"name"`
	Provider            string      `json:"provider"`
	URL                 string      `json:"url"`
	SecretSet           bool        `json:"secretSet"`
	Enabled             bool        `json:"enabled"`
	LastDeliveryAt      *httpx.Time `json:"lastDeliveryAt"`
	LastDeliveryStatus  *int32      `json:"lastDeliveryStatus"`
	LastDeliveryError   *string     `json:"lastDeliveryError"`
	ConsecutiveFailures int32       `json:"consecutiveFailures"`
	CreatedAt           httpx.Time  `json:"createdAt"`
	UpdatedAt           httpx.Time  `json:"updatedAt"`
}

func toAdminWebhook(w *webhooks.Webhook) adminWebhook {
	return adminWebhook{
		ID:                  w.ID,
		Name:                w.Name,
		Provider:            w.Provider,
		URL:                 w.MaskedURL(),
		SecretSet:           w.SecretSet,
		Enabled:             w.Enabled,
		LastDeliveryAt:      httpx.TimePtr(w.LastDeliveryAt),
		LastDeliveryStatus:  w.LastDeliveryStatus,
		LastDeliveryError:   w.LastDeliveryError,
		ConsecutiveFailures: w.ConsecutiveFailures,
		CreatedAt:           httpx.Time(w.CreatedAt),
		UpdatedAt:           httpx.Time(w.UpdatedAt),
	}
}

// testResult is the AdminWebhookTestResult schema.
type testResult struct {
	OK     bool    `json:"ok"`
	Status *int    `json:"status"`
	Error  *string `json:"error"`
}

func (a *API) list(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.webhooks.List(r.Context())
	if err != nil {
		return err
	}
	items := make([]adminWebhook, len(rows))
	for i := range rows {
		items[i] = toAdminWebhook(&rows[i])
	}
	return httpx.OK(w, httpx.NewItems(items))
}

type createBody struct {
	Name     httpx.Optional[string] `json:"name"`
	Provider httpx.Optional[string] `json:"provider"`
	URL      httpx.Optional[string] `json:"url"`
	Secret   httpx.Optional[string] `json:"secret"`
	Enabled  httpx.Optional[bool]   `json:"enabled"`
}

func (a *API) create(w http.ResponseWriter, r *http.Request) error {
	var body createBody
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	in := webhooks.CreateInput{
		Name:    requiredTrimmed(v, "name", body.Name, webhooks.NameMaxLength),
		URL:     requiredTrimmed(v, "url", body.URL, webhooks.URLMaxLength),
		Secret:  optionalTrimmed(v, "secret", body.Secret, webhooks.SecretMaxLength),
		Enabled: true,
	}
	switch {
	case !body.Provider.Set:
		v.Add("provider", "Required")
	case body.Provider.Null || !webhooks.IsProvider(body.Provider.Value):
		v.Add("provider", "Must be one of: discord, fluxer, generic")
	default:
		in.Provider = body.Provider.Value
	}
	if body.Enabled.Set {
		if body.Enabled.Null {
			v.Add("enabled", "Expected boolean")
		} else {
			in.Enabled = body.Enabled.Value
		}
	}
	if err := v.Err(); err != nil {
		return err
	}
	created, err := a.webhooks.Create(r.Context(), in)
	if err != nil {
		return mapError(err)
	}
	return httpx.Created(w, toAdminWebhook(&created))
}

type updateBody struct {
	Name    httpx.Optional[string] `json:"name"`
	URL     httpx.Optional[string] `json:"url"`
	Secret  httpx.Optional[string] `json:"secret"`
	Enabled httpx.Optional[bool]   `json:"enabled"`
}

func (a *API) update(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUUID(r, "webhookId")
	if err != nil {
		return err
	}
	var body updateBody
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	var in webhooks.UpdateInput
	if body.Name.Set {
		name := requiredTrimmed(v, "name", body.Name, webhooks.NameMaxLength)
		in.Name = &name
	}
	if body.URL.Set {
		url := requiredTrimmed(v, "url", body.URL, webhooks.URLMaxLength)
		in.URL = &url
	}
	// Absent keeps the stored secret; blank removes it.
	if body.Secret.Set {
		secret := optionalTrimmed(v, "secret", body.Secret, webhooks.SecretMaxLength)
		in.Secret = &secret
	}
	if body.Enabled.Set {
		if body.Enabled.Null {
			v.Add("enabled", "Expected boolean")
		} else {
			in.Enabled = &body.Enabled.Value
		}
	}
	// Unknown properties are ignored, so they do not count as an update.
	if !body.Name.Set && !body.URL.Set && !body.Secret.Set && !body.Enabled.Set {
		v.Add("", "No updates provided")
	}
	if err := v.Err(); err != nil {
		return err
	}
	updated, err := a.webhooks.Update(r.Context(), id, in)
	if err != nil {
		return mapError(err)
	}
	return httpx.OK(w, toAdminWebhook(&updated))
}

func (a *API) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUUID(r, "webhookId")
	if err != nil {
		return err
	}
	if err := a.webhooks.Delete(r.Context(), id); err != nil {
		return mapError(err)
	}
	return httpx.NoContent(w)
}

func (a *API) test(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUUID(r, "webhookId")
	if err != nil {
		return err
	}
	result, err := a.webhooks.Test(r.Context(), id)
	if err != nil {
		return mapError(err)
	}
	out := testResult{OK: result.OK, Status: result.StatusPtr()}
	if !result.OK {
		out.Error = &result.Error
	}
	return httpx.OK(w, out)
}

func mapError(err error) error {
	if errors.Is(err, webhooks.ErrNotFound) {
		return httpx.NotFound("Webhook not found")
	}
	var invalid *webhooks.InvalidURLError
	if errors.As(err, &invalid) {
		return httpx.BadRequest(invalid.Message).WithCode("invalid_webhook_url")
	}
	return err
}

// requiredTrimmed reads a string that must be non-empty after trimming and
// at most max characters.
func requiredTrimmed(v *httpx.Validator, path string, field httpx.Optional[string], max int) string {
	if !field.Set {
		v.Add(path, "Required")
		return ""
	}
	if field.Null {
		v.Add(path, "Expected string")
		return ""
	}
	value := strings.TrimSpace(field.Value)
	if value == "" {
		v.Add(path, "Must not be empty")
		return ""
	}
	checkLength(v, path, value, max)
	return value
}

// optionalTrimmed reads an optional trimmed string of at most max
// characters; absent is "".
func optionalTrimmed(v *httpx.Validator, path string, field httpx.Optional[string], max int) string {
	if !field.Set {
		return ""
	}
	if field.Null {
		v.Add(path, "Expected string")
		return ""
	}
	value := strings.TrimSpace(field.Value)
	checkLength(v, path, value, max)
	return value
}

// checkLength counts UTF-16 code units, as the spec's maxLength does for the
// web client.
func checkLength(v *httpx.Validator, path, value string, max int) {
	v.Check(httpx.JSLength(value) <= max, path, "Must be at most "+strconv.Itoa(max)+" characters")
}
