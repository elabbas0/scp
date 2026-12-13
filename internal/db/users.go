package db

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"
)

type User struct {
	ID        int64
	Name      string
	Pass      string
	Level     int
	Bio       string
	Banned    bool
	CreatedAt int64
	SeenAt    int64
}

const userCols = `id,name,pass,level,bio,banned,created_at,seen_at`

func scanUser(s interface{ Scan(...any) error }) (*User, error) {
	var u User
	var banned int
	err := s.Scan(&u.ID, &u.Name, &u.Pass, &u.Level, &u.Bio, &banned, &u.CreatedAt, &u.SeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	u.Banned = banned != 0
	return &u, err
}

var ErrTaken = errors.New("name taken")

// CreateUser adds a user. The first account becomes O5 (level 5).
func (d *DB) CreateUser(name, passHash string) (*User, error) {
	var u *User
	err := d.Tx(func(tx *sql.Tx) error {
		var n int
		tx.QueryRow(`SELECT count(*) FROM users`).Scan(&n)
		level := 1
		if n == 0 {
			level = 5
		}
		var exists int
		tx.QueryRow(`SELECT 1 FROM users WHERE name=?`, name).Scan(&exists)
		if exists == 1 {
			return ErrTaken
		}
		res, err := tx.Exec(`INSERT INTO users(name,pass,level,created_at) VALUES(?,?,?,?)`, name, passHash, level, now())
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		u = &User{ID: id, Name: name, Pass: passHash, Level: level, CreatedAt: now()}
		return nil
	})
	return u, err
}

func (d *DB) UserByName(name string) (*User, error) {
	return scanUser(d.R.QueryRow(`SELECT `+userCols+` FROM users WHERE name=?`, name))
}

func (d *DB) User(id int64) (*User, error) {
	return scanUser(d.R.QueryRow(`SELECT `+userCols+` FROM users WHERE id=?`, id))
}

func (d *DB) Users(limit, offset int) ([]User, error) {
	rows, err := d.R.Query(`SELECT `+userCols+` FROM users ORDER BY level DESC, name LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

func (d *DB) SetLevel(id int64, level int) error {
	_, err := d.W.Exec(`UPDATE users SET level=? WHERE id=?`, level, id)
	return err
}

func (d *DB) SetBanned(id int64, banned bool) error {
	return d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE users SET banned=? WHERE id=?`, b2i(banned), id); err != nil {
			return err
		}
		if banned {
			_, err := tx.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
			return err
		}
		return nil
	})
}

func (d *DB) SetBio(id int64, bio string) error {
	_, err := d.W.Exec(`UPDATE users SET bio=? WHERE id=?`, bio, id)
	return err
}

func (d *DB) SetPassword(id int64, hash string) error {
	_, err := d.W.Exec(`UPDATE users SET pass=? WHERE id=?`, hash, id)
	return err
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

const sessionTTL = 30 * 24 * time.Hour

// NewSession returns a fresh session token. Only its hash is stored.
func (d *DB) NewSession(userID int64) (string, error) {
	b := make([]byte, 32)
	rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	_, err := d.W.Exec(`INSERT INTO sessions(id,user_id,expires) VALUES(?,?,?)`, hashToken(tok), userID, time.Now().Add(sessionTTL).Unix())
	if err == nil {
		d.W.Exec(`DELETE FROM sessions WHERE expires<?`, now())
	}
	return tok, err
}

// SessionUser resolves a session token to its user.
func (d *DB) SessionUser(tok string) (*User, error) {
	u, err := scanUser(d.R.QueryRow(`SELECT u.id,u.name,u.pass,u.level,u.bio,u.banned,u.created_at,u.seen_at
		FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.id=? AND s.expires>? AND u.banned=0`, hashToken(tok), now()))
	if err == nil && now()-u.SeenAt > 300 {
		go d.W.Exec(`UPDATE users SET seen_at=? WHERE id=?`, now(), u.ID)
	}
	return u, err
}

func (d *DB) EndSession(tok string) {
	d.W.Exec(`DELETE FROM sessions WHERE id=?`, hashToken(tok))
}

type AuditEntry struct {
	At     int64
	User   string
	Action string
	Target string
	Detail string
}

func (d *DB) Audit(u *User, action, target, detail string) {
	var id any
	name := "anonymous"
	if u != nil {
		id, name = u.ID, u.Name
	}
	d.W.Exec(`INSERT INTO audit(at,user_id,user_name,action,target,detail) VALUES(?,?,?,?,?,?)`, now(), id, name, action, target, detail)
}

func (d *DB) AuditLog(limit int) ([]AuditEntry, error) {
	rows, err := d.R.Query(`SELECT at,user_name,action,target,detail FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var a AuditEntry
		rows.Scan(&a.At, &a.User, &a.Action, &a.Target, &a.Detail)
		out = append(out, a)
	}
	return out, rows.Err()
}
