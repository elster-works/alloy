package spectest

import (
	"strings"
	"testing"
)

func TestOpenAPISpec(t *testing.T) {
	s := Load(t)
	report := func(what string, problems []string) {
		t.Helper()
		if len(problems) > 0 {
			t.Errorf("%s (%d):\n  %s", what, len(problems), strings.Join(problems, "\n  "))
		}
	}
	if len(s.schemaPointers()) == 0 {
		t.Error("found no schemas")
	}
	report("operation id problems", s.operationIDProblems())
	report("unresolved $refs", s.refProblems())
	report("schemas that do not compile", s.schemaProblems())
	report("response problems", s.responseProblems())
	report("security problems", s.securityProblems())
	for _, op := range s.ops {
		if len(op.Tags) == 1 && op.Tags[0] == "discovery" && !op.Access.Required && !op.BrowseGated {
			t.Errorf("%s is missing x-browse-gated", op.ID)
		}
	}
}
