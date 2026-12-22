package spectest

import (
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

// Check fails the test unless res, from a testutil.Client, conforms to the
// spec's declaration of operationID, and returns res for chaining:
//
//	res := spectest.Check(t, client.Get("/api/v1/clips/"+id).Expect(t, 200), "getClip")
func Check(t testing.TB, res *testutil.Response, operationID string) *testutil.Response {
	t.Helper()
	Load(t).CheckReply(t, operationID, replyOf(res))
	return res
}

// CheckError verifies the expected error and the operation's response schema.
func CheckError(t testing.TB, res *testutil.Response, operationID string, status int, code string) *testutil.Response {
	t.Helper()
	return Check(t, res.ExpectError(t, status, code), operationID)
}

// Request fails the test unless body is a legal JSON request body for
// operationID, and returns body so the check sits inline:
//
//	client.Do("POST", "/api/v1/clips", spectest.Request(t, "createClip", body))
func Request[T any](t testing.TB, operationID string, body T) T {
	t.Helper()
	Load(t).CheckRequest(t, operationID, body)
	return body
}

func replyOf(res *testutil.Response) Reply {
	r := Reply{Status: res.StatusCode, Header: res.Header, Body: res.Body}
	if res.Request != nil {
		r.Method = res.Request.Method
	}
	return r
}
