package backend

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

const (
	manager    = "Руководитель"
	operator   = "Оператор"
	technician = "Мастер"
	cookieName = "center_session"
	sessionTTL = 8 * time.Hour
)

type identity struct {
	Login    string `json:"login"`
	Role     string `json:"role"`
	Name     string `json:"name"`
	Employee int64  `json:"employee"`
}
type userKey struct{}

func current(r *http.Request) identity {
	u, _ := r.Context().Value(userKey{}).(identity)
	return u
}
func forbidden() error {
	return &APIError{Status: 403, Code: "forbidden", Message: "Нет прав на это действие"}
}
func unauthorized() error {
	return &APIError{Status: 401, Code: "unauthorized", Message: "Войдите в систему"}
}

var permissions = map[string][]string{
	operator:   {"create", "edit", "client", "equipment", "assign", "accept", "approve", "cancel", "close", "enqueue", "claim"},
	technician: {"start", "diagnose", "repair", "reserve", "release", "finish", "discard", "revise", "ready", "claim"},
	manager:    {"staff", "part", "access", "disable"},
}

func (u identity) allows(action string) bool {
	for _, a := range permissions[u.Role] {
		if a == action {
			return true
		}
	}
	return false
}
func (u identity) route(path string) bool {
	switch path {
	case "/api/center", "/api/center/action", "/api/me", "/api/logout", "/api/reports/queue-load":
		return true
	case "/api/queue/enqueue":
		return u.allows("enqueue")
	case "/api/queue/claim":
		return u.allows("claim")
	case "/api/access", "/api/reports/payments", "/api/reports/repair-progress", "/api/reports/compatibility":
		return u.Role == manager
	}
	return false
}

var validLogin = regexp.MustCompile(`^[a-z0-9._-]{3,48}$`)

func hashPassword(login, password string) (string, error) {
	if !validLogin.MatchString(login) {
		return "", bad("Логин от 3 до 48 знаков — латинские буквы, цифры, точка, дефис или подчёркивание")
	}
	if utf8.RuneCountInString(password) < 10 || len(password) > 72 || strings.TrimSpace(password) == "" {
		return "", bad("Пароль должен содержать минимум 10 символов и занимать до 72 байт")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

// Explicit local bootstrap, never exposed over HTTP.
func InitManager() error {
	b, err := io.ReadAll(io.LimitReader(os.Stdin, 80))
	if err != nil {
		return err
	}
	hash, err := hashPassword("manager", strings.TrimRight(string(b), "\r\n"))
	if err != nil {
		return fmt.Errorf("нужен пароль от 10 символов до 72 байт через stdin")
	}
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec("INSERT INTO center_account(login,password_hash) VALUES('manager',$1)", hash)
	return err
}
func (api *businessAPI) access(r *http.Request) (any, error) {
	var in struct {
		Employee        int64
		Login, Password string
		Disable         bool
	}
	if err := DecodeAPIBody(r, &in); err != nil {
		return nil, err
	}
	if in.Employee <= 0 {
		return nil, bad("Выберите сотрудника")
	}
	in.Login = strings.ToLower(strings.TrimSpace(in.Login))
	var hash string
	var err error
	if !in.Disable {
		hash, err = hashPassword(in.Login, in.Password)
		if err != nil {
			return nil, err
		}
	}
	tx, err := api.pg.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var login string
	if in.Disable {
		err = tx.QueryRow("UPDATE center_account SET enabled=false WHERE employee_id=$1 RETURNING login", in.Employee).Scan(&login)
	} else {
		err = tx.QueryRow(`INSERT INTO center_account(employee_id,login,password_hash)
 SELECT id,$2,$3 FROM employee WHERE id=$1 AND specialization IN ('Оператор','Мастер')
 ON CONFLICT(employee_id) DO UPDATE SET password_hash=excluded.password_hash,login=excluded.login,enabled=true RETURNING login`, in.Employee, in.Login, hash).Scan(&login)
	}
	var pe *pq.Error
	if errors.As(err, &pe) && pe.Code == "23505" {
		return nil, bad("Этот логин уже занят")
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, bad("Сотрудник или учётная запись не найдены")
	}
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec("DELETE FROM center_session WHERE login=$1", login); err != nil {
		return nil, err
	}
	return map[string]bool{"enabled": !in.Disable}, tx.Commit()
}

func digest(token string) []byte { sum := sha256.Sum256([]byte(token)); return sum[:] }
func sessionCookie(r *http.Request, token string, age int) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: age}
}

var loginSlots = make(chan struct{}, 4)

func (api *businessAPI) login(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Login, Password string }
	if err := DecodeAPIBody(r, &in); err != nil {
		return err
	}
	select {
	case loginSlots <- struct{}{}:
		defer func() { <-loginSlots }()
	default:
		return &APIError{Status: 429, Code: "busy", Message: "Повторите вход позже"}
	}
	in.Login = strings.ToLower(strings.TrimSpace(in.Login))
	var hash string
	err := api.pg.QueryRowContext(r.Context(), "SELECT password_hash FROM center_account WHERE login=$1 AND enabled", in.Login).Scan(&hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Unavailable("postgresql", err)
	}
	if err != nil {
		hash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil || err != nil || len(in.Password) > 72 {
		return &APIError{Status: 401, Code: "invalid_credentials", Message: "Неверный логин или пароль"}
	}
	var buf [32]byte
	if _, err = rand.Read(buf[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(buf[:])
	tx, err := api.pg.BeginTx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ok bool
	if err = tx.QueryRow("SELECT enabled AND password_hash=$2 FROM center_account WHERE login=$1 FOR UPDATE", in.Login, hash).Scan(&ok); err != nil || !ok {
		return unauthorized()
	}
	if _, err = tx.Exec("DELETE FROM center_session WHERE expires_at<=now()"); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO center_session(digest,login,expires_at) VALUES($1,$2,$3)", digest(token), in.Login, time.Now().Add(sessionTTL)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	http.SetCookie(w, sessionCookie(r, token, int(sessionTTL.Seconds())))
	writeAPIJSON(w, 200, map[string]bool{"ok": true})
	return nil
}
func (api *businessAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	path := r.URL.Path
	switch path {
	case "/", "/style.css", "/app.js", "/openapi.yaml":
		api.routes.Dispatch(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	if r.Method == "POST" && r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		writeAPIError(w, forbidden())
		return
	}
	if path == "/api/login" && r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := api.login(w, r); err != nil {
			writeAPIError(w, err)
		}
		return
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil || len(cookie.Value) != 64 {
		writeAPIError(w, unauthorized())
		return
	}
	key := digest(cookie.Value)
	if path == "/api/logout" && r.Method == "POST" {
		if _, err = api.pg.ExecContext(ctx, "DELETE FROM center_session WHERE digest=$1", key); err != nil {
			writeAPIError(w, err)
			return
		}
		http.SetCookie(w, sessionCookie(r, "", -1))
		writeAPIJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	var u identity
	err = api.pg.QueryRowContext(ctx, `SELECT a.login,coalesce(e.id,0),coalesce(e.full_name,'Руководитель'),
 CASE WHEN a.employee_id IS NULL THEN 'Руководитель' ELSE coalesce(e.specialization,'') END
 FROM center_session s JOIN center_account a USING(login) LEFT JOIN employee e ON e.id=a.employee_id
 WHERE s.digest=$1 AND s.expires_at>now() AND a.enabled`, key).Scan(&u.Login, &u.Employee, &u.Name, &u.Role)
	if errors.Is(err, sql.ErrNoRows) {
		writeAPIError(w, unauthorized())
		return
	}
	if err != nil {
		writeAPIError(w, Unavailable("postgresql", err))
		return
	}
	if permissions[u.Role] == nil || !u.route(path) {
		writeAPIError(w, forbidden())
		return
	}
	if path == "/api/me" && r.Method == "GET" {
		writeAPIJSON(w, 200, map[string]any{"user": u, "actions": permissions[u.Role]})
		return
	}
	api.routes.Dispatch(w, r.WithContext(context.WithValue(ctx, userKey{}, u)))
}
