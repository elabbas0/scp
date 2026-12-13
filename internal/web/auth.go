package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/elabbas0/scp/internal/db"
	"golang.org/x/crypto/argon2"
)

const (
	argonTime = 2
	argonMem  = 19 * 1024
	argonPar  = 1
)

// HashPassword returns an argon2id hash in PHC format.
func HashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	k := argon2.IDKey([]byte(pw), salt, argonTime, argonMem, argonPar, 32)
	e := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMem, argonTime, argonPar, e.EncodeToString(salt), e.EncodeToString(k))
}

func checkPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	e := base64.RawStdEncoding
	salt, err1 := e.DecodeString(parts[4])
	want, err2 := e.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// a valid hash for timing-equalised failed logins
var dummyHash = HashPassword("not a real password")

var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{2,31}$`)
	reserved = regexp.MustCompile(`(?i)^(o5|admin|administrator|the[-_.]?administrator|root|system|foundation|scp|moderator|staff|overseer)`)
)

// ValidateNewUser checks a name and password for registration.
func ValidateNewUser(name, pw string) error {
	if !nameRe.MatchString(name) {
		return errors.New("Designations are 3 to 32 letters, digits, dots, dashes or underscores.")
	}
	if reserved.MatchString(name) {
		return errors.New("That designation is classified.")
	}
	return validatePassword(name, pw)
}

func validatePassword(name, pw string) error {
	if utf8.RuneCountInString(pw) < 10 {
		return errors.New("Passphrases need at least 10 characters.")
	}
	if len(pw) > 256 {
		return errors.New("That passphrase is too long.")
	}
	if strings.EqualFold(pw, name) || strings.Contains(strings.ToLower(pw), "password") {
		return errors.New("Choose a passphrase that is harder to guess.")
	}
	return nil
}

func safeNext(n string) string {
	if !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.HasPrefix(n, "/\\") {
		return "/"
	}
	return n
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	v := s.view0(r, "Log in")
	v.D = map[string]any{"Next": safeNext(r.URL.Query().Get("next"))}
	s.render(w, 200, "login", v)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	name, pw := strings.TrimSpace(r.FormValue("name")), r.FormValue("password")
	next := safeNext(r.FormValue("next"))
	fail := func(msg string) {
		v := s.view0(r, "Log in")
		v.D = map[string]any{"Next": next, "Name": name, "Error": msg}
		s.render(w, 401, "login", v)
	}
	if !s.limiter.allow("login:" + s.clientIP(r)) {
		fail("Too many attempts. Wait a few minutes.")
		return
	}
	u, err := s.db.UserByName(name)
	if err != nil {
		checkPassword(dummyHash, pw)
		fail("Unknown designation or wrong passphrase.")
		return
	}
	if !checkPassword(u.Pass, pw) {
		fail("Unknown designation or wrong passphrase.")
		return
	}
	if u.Banned {
		fail("This account has been suspended.")
		return
	}
	tok, err := s.db.NewSession(u.ID)
	if err != nil {
		fail("Could not start a session.")
		return
	}
	s.setSession(w, tok, 30*24*3600)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) registerForm(w http.ResponseWriter, r *http.Request) {
	v := s.view0(r, "Request clearance")
	v.D = map[string]any{}
	s.render(w, 200, "register", v)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	name, pw := strings.TrimSpace(r.FormValue("name")), r.FormValue("password")
	fail := func(code int, msg string) {
		v := s.view0(r, "Request clearance")
		v.D = map[string]any{"Name": name, "Error": msg}
		s.render(w, code, "register", v)
	}
	if !s.limiter.allow("register:" + s.clientIP(r)) {
		fail(429, "Too many attempts. Wait a few minutes.")
		return
	}
	if r.FormValue("nda") != "on" {
		fail(400, "You must accept the non-disclosure agreement.")
		return
	}
	if pw != r.FormValue("password2") {
		fail(400, "The passphrases do not match.")
		return
	}
	if err := ValidateNewUser(name, pw); err != nil {
		fail(400, err.Error())
		return
	}
	u, err := s.db.CreateUser(name, HashPassword(pw))
	if errors.Is(err, db.ErrTaken) {
		fail(409, "That designation is already assigned.")
		return
	}
	if err != nil {
		fail(500, "Registration failed.")
		return
	}
	s.db.Audit(u, "register", u.Name, fmt.Sprintf("level %d", u.Level))
	tok, err := s.db.NewSession(u.ID)
	if err == nil {
		s.setSession(w, tok, 30*24*3600)
	}
	http.Redirect(w, r, "/_/account?welcome=1", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.db.EndSession(c.Value)
	}
	s.setSession(w, "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) account(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if u == nil {
		http.Redirect(w, r, "/_/login?next=/_/account", http.StatusSeeOther)
		return
	}
	v := s.view0(r, "Your file")
	v.D = map[string]any{"Welcome": r.URL.Query().Get("welcome") == "1", "Saved": r.URL.Query().Get("saved") == "1"}
	s.render(w, 200, "account", v)
}

func (s *Server) accountSave(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if u == nil {
		http.Redirect(w, r, "/_/login", http.StatusSeeOther)
		return
	}
	fail := func(msg string) {
		v := s.view0(r, "Your file")
		v.D = map[string]any{"Error": msg}
		s.render(w, 400, "account", v)
	}
	bio := strings.TrimSpace(r.FormValue("bio"))
	if utf8.RuneCountInString(bio) > 2000 {
		fail("Keep the biography under 2,000 characters.")
		return
	}
	if np := r.FormValue("new_password"); np != "" {
		if !checkPassword(u.Pass, r.FormValue("password")) {
			fail("The current passphrase is wrong.")
			return
		}
		if err := validatePassword(u.Name, np); err != nil {
			fail(err.Error())
			return
		}
		s.db.SetPassword(u.ID, HashPassword(np))
	}
	s.db.SetBio(u.ID, bio)
	http.Redirect(w, r, "/_/account?saved=1", http.StatusSeeOther)
}
