package api

import (
	"strings"
	"testing"

	"deployhelper/agent/internal/authdb"
)

func validReq() registerReq {
	return registerReq{
		Email:    "  Jane@Example.COM ",
		Password: "correct horse",
		Profile:  authdb.Profile{FirstName: " Jane ", LastName: "Doe"},
	}
}

func TestValidateRegistrationNormalises(t *testing.T) {
	req := validReq()
	req.Phone = "+91 (98765) 43-210"
	req.Country = " India "
	req.AccountType = "company"
	req.CompanyName = "Acme Pvt Ltd"
	req.CompanyWebsite = "acme.example"
	req.CompanySize = "11-50"
	req.UseCase = "startup"

	u, err := validateRegistration(req)
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string][2]string{
		"email":   {u.Email, "jane@example.com"},
		"first":   {u.FirstName, "Jane"},
		"phone":   {u.Phone, "+919876543210"},
		"country": {u.Country, "India"},
		"website": {u.CompanyWebsite, "https://acme.example"},
	}
	for name, c := range checks {
		if c[0] != c[1] {
			t.Errorf("%s: got %q, want %q", name, c[0], c[1])
		}
	}
}

func TestValidateRegistrationDefaultsToPersonalAndDropsCompanyFields(t *testing.T) {
	req := validReq()
	req.CompanyName = "Ignored Inc"
	u, err := validateRegistration(req)
	if err != nil {
		t.Fatal(err)
	}
	if u.AccountType != "personal" || u.CompanyName != "" {
		t.Errorf("got type %q company %q, want personal with no company", u.AccountType, u.CompanyName)
	}
}

func TestValidateRegistrationRejects(t *testing.T) {
	cases := map[string]func(*registerReq){
		"bad email":            func(r *registerReq) { r.Email = "nope" },
		"short password":       func(r *registerReq) { r.Password = "short" },
		"long password":        func(r *registerReq) { r.Password = strings.Repeat("a", 73) },
		"missing first name":   func(r *registerReq) { r.FirstName = "  " },
		"missing last name":    func(r *registerReq) { r.LastName = "" },
		"control chars":        func(r *registerReq) { r.FirstName = "Ja\x00ne" },
		"bad phone":            func(r *registerReq) { r.Phone = "call me" },
		"bad account type":     func(r *registerReq) { r.AccountType = "enterprise" },
		"company without name": func(r *registerReq) { r.AccountType = "company" },
		"bad company size": func(r *registerReq) {
			r.AccountType, r.CompanyName, r.CompanySize = "company", "Acme", "huge"
		},
		"bad website": func(r *registerReq) {
			r.AccountType, r.CompanyName, r.CompanyWebsite = "company", "Acme", "javascript:alert(1)"
		},
		"bad use case": func(r *registerReq) { r.UseCase = "crime" },
		"bad referral": func(r *registerReq) { r.ReferralSource = "carrier pigeon" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			req := validReq()
			mutate(&req)
			if _, err := validateRegistration(req); err == nil {
				t.Error("expected an error")
			}
		})
	}
}
