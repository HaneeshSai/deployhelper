package api

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"deployhelper/agent/internal/authdb"
)

type registerReq struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	authdb.Profile
}

// Allowed values for the sign-up dropdowns; the site's form uses the same keys.
var (
	accountTypes    = setOf("personal", "company")
	companySizes    = setOf("1", "2-10", "11-50", "51-200", "201-1000", "1000+")
	useCases        = setOf("personal", "startup", "agency", "internal", "learning", "other")
	referralSources = setOf("search", "github", "twitter", "youtube", "reddit", "friend", "other")

	phonePattern = regexp.MustCompile(`^\+?[0-9]{7,15}$`)
	phoneNoise   = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "")
)

func setOf(vals ...string) map[string]bool {
	m := make(map[string]bool, len(vals))
	for _, v := range vals {
		m[v] = true
	}
	return m
}

// cleanText trims s and rejects control characters and over-long values.
func cleanText(s string, max int) (string, bool) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

// oneOf validates an optional dropdown value.
func oneOf(v string, allowed map[string]bool) bool {
	return v == "" || allowed[v]
}

func normalizeWebsite(raw string) (string, bool) {
	if raw == "" {
		return "", true
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.Contains(u.Host, ".") {
		return "", false
	}
	return raw, true
}

// validateRegistration checks and normalises a sign-up request, returning the
// user to store (without a password hash) or a message safe to show the user.
func validateRegistration(req registerReq) (*authdb.User, error) {
	u := &authdb.User{}
	p := &u.Profile
	var ok bool

	u.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if !validEmail(u.Email) {
		return nil, errors.New("enter a valid email address")
	}
	// bcrypt only looks at the first 72 bytes, so longer passwords are refused
	// rather than silently truncated.
	if len(req.Password) < 8 || len(req.Password) > 72 {
		return nil, errors.New("password must be 8 to 72 characters")
	}

	if p.FirstName, ok = cleanText(req.FirstName, 60); !ok || p.FirstName == "" {
		return nil, errors.New("enter your first name")
	}
	if p.LastName, ok = cleanText(req.LastName, 60); !ok || p.LastName == "" {
		return nil, errors.New("enter your last name")
	}

	phone := phoneNoise.Replace(strings.TrimSpace(req.Phone))
	if phone != "" && !phonePattern.MatchString(phone) {
		return nil, errors.New("enter a valid phone number, including the country code")
	}
	p.Phone = phone

	if p.Country, ok = cleanText(req.Country, 80); !ok {
		return nil, errors.New("country is too long")
	}

	p.AccountType = req.AccountType
	if p.AccountType == "" {
		p.AccountType = "personal"
	}
	if !accountTypes[p.AccountType] {
		return nil, errors.New("choose personal or company")
	}
	if p.AccountType == "company" {
		if p.CompanyName, ok = cleanText(req.CompanyName, 100); !ok || p.CompanyName == "" {
			return nil, errors.New("enter your company name")
		}
		if p.JobTitle, ok = cleanText(req.JobTitle, 80); !ok {
			return nil, errors.New("job title is too long")
		}
		if !oneOf(req.CompanySize, companySizes) {
			return nil, errors.New("choose a valid company size")
		}
		p.CompanySize = req.CompanySize
		site, ok := cleanText(req.CompanyWebsite, 200)
		if !ok {
			return nil, errors.New("enter a valid company website")
		}
		if p.CompanyWebsite, ok = normalizeWebsite(site); !ok {
			return nil, errors.New("enter a valid company website")
		}
	}

	if !oneOf(req.UseCase, useCases) {
		return nil, errors.New("choose what you plan to deploy from the list")
	}
	p.UseCase = req.UseCase
	if !oneOf(req.ReferralSource, referralSources) {
		return nil, errors.New("choose how you heard about us from the list")
	}
	p.ReferralSource = req.ReferralSource
	p.MarketingOptIn = req.MarketingOptIn

	return u, nil
}
