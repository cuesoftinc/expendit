package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type confirmBody struct {
	AcceptIncomplete bool `json:"accept_incomplete"`
}

func TestDecodeOptionalTakesAnEmptyBodyAndTheAcceptance(t *testing.T) {
	cases := []struct {
		name, body string
		ok, accept bool
	}{
		{"no body", "", true, false},
		{"accepted", `{"accept_incomplete": true}`, true, true},
		{"declined", `{"accept_incomplete": false}`, true, false},
		{"unknown field", `{"accept": true}`, false, false},
		{"not json", `{`, false, false},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		var in confirmBody
		ok := decodeOptional(rec, httptest.NewRequest(http.MethodPost, "/import/x/confirm", strings.NewReader(c.body)), &in)
		if ok != c.ok || in.AcceptIncomplete != c.accept || (!c.ok && rec.Code != http.StatusBadRequest) {
			t.Errorf("%s: ok=%v accept=%v status=%d", c.name, ok, in.AcceptIncomplete, rec.Code)
		}
	}
}
