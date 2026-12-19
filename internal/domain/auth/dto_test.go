package domain_auth

import (
	"strings"
	"testing"
)

func TestRegisterValidate(t *testing.T) {
	ok := []string{"John.Doe@Gmail.com ", " a@b.co", "x@mail.company.online", "a+tag@sub.domain.in"}
	for _, e := range ok {
		r := RegisterUserRequest{Email: e, Name: "A", Password: "secret1"}
		if err := r.Validate(); err != nil {
			t.Errorf("%q rejected: %v", e, err)
		}
		if r.Email != strings.ToLower(strings.TrimSpace(e)) {
			t.Errorf("%q not normalised: %q", e, r.Email)
		}
	}
	for _, e := range []string{"nope", "a@b", "a b@c.com"} {
		r := RegisterUserRequest{Email: e, Name: "A", Password: "secret1"}
		if r.Validate() == nil {
			t.Errorf("%q accepted", e)
		}
	}
	for _, p := range []string{"12345", strings.Repeat("x", 73)} {
		r := RegisterUserRequest{Email: "a@b.com", Name: "A", Password: p}
		if r.Validate() == nil {
			t.Errorf("password of %d bytes accepted", len(p))
		}
	}
}

func TestLoginNormalisesEmail(t *testing.T) {
	r := LoginUserRequest{Email: " John@Gmail.COM ", Password: "x"}
	if err := r.Validate(); err != nil || r.Email != "john@gmail.com" {
		t.Fatalf("got %q %v", r.Email, err)
	}
}
