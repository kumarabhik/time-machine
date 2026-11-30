// Package demo enforces the guest demo's rules (design §32.13, DEC-063): one session per browser,
// guests run replay only, runs per hour per session plus global limits, a kill switch, and a reset
// that starts a new session and deletes nothing.
package demo

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Config is the demo policy. Every limit is at least 1.
type Config struct {
	GuestMode         bool   // false: guest tokens are refused
	KillSwitch        bool   // true: no new investigation starts, guest or admin
	Mode              string // the API's LLM_MODE: live | replay
	RunsPerHour       int    // per guest session, rolling hour
	GlobalRunsPerHour int    // all guest sessions together, rolling hour
	MaxActiveRuns     int    // guest investigations not yet terminal
}

// maxLimit bounds every limit; a larger value is a configuration mistake.
const maxLimit = 10000

// Validate refuses limits outside 1..maxLimit, a per-session limit above the global one, and an
// unknown mode.
func (c Config) Validate() error {
	for name, v := range map[string]int{"runs per hour": c.RunsPerHour, "global runs per hour": c.GlobalRunsPerHour, "max active runs": c.MaxActiveRuns} {
		if v < 1 || v > maxLimit {
			return fmt.Errorf("demo: %s must be 1 to %d, got %d", name, maxLimit, v)
		}
	}
	if c.RunsPerHour > c.GlobalRunsPerHour {
		return fmt.Errorf("demo: runs per hour (%d) is above the global runs per hour (%d)", c.RunsPerHour, c.GlobalRunsPerHour)
	}
	if c.Mode != "live" && c.Mode != "replay" {
		return fmt.Errorf("demo: mode must be live or replay, got %q", c.Mode)
	}
	return nil
}

// Service applies the policy against the database.
type Service struct {
	Pool   *pgxpool.Pool
	Config Config
}

var (
	// ErrPaused means the kill switch is on.
	ErrPaused = errors.New("demo: the kill switch is on; no new investigation starts")
	// ErrGuestReplayOnly means a guest asked to start while the API runs live.
	ErrGuestReplayOnly = errors.New("demo: guests run in replay mode only")
	// ErrGuestModeOff means guest tokens are not accepted.
	ErrGuestModeOff = errors.New("demo: guest mode is off")
	// ErrUnknownSession means the session does not exist or was reset.
	ErrUnknownSession = errors.New("demo: unknown or reset session")
	// ErrActiveRun means the session still has an investigation that is not terminal.
	ErrActiveRun = errors.New("demo: the session has an active investigation")
)

// LimitError is a demo limit that was reached. RetryAfter is how long until a run may start.
type LimitError struct {
	Code       string // RUNS_PER_HOUR_LIMIT | GLOBAL_RUNS_PER_HOUR_LIMIT | ACTIVE_RUNS_LIMIT
	Message    string
	RetryAfter time.Duration
}

func (e *LimitError) Error() string { return "demo: " + e.Message }

var sessionIDRe = regexp.MustCompile(`^ses_[0-9a-f]{32}$`)

// ValidSessionID reports whether s has the shape of a session ID.
func ValidSessionID(s string) bool { return sessionIDRe.MatchString(s) }

func newSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("demo: session id: %w", err)
	}
	return "ses_" + hex.EncodeToString(b[:]), nil
}

// CheckStart refuses a start before any work: the kill switch for everyone, then guest mode and
// replay-only for guests.
func (s *Service) CheckStart(guest bool) error {
	switch {
	case s.Config.KillSwitch:
		return ErrPaused
	case guest && !s.Config.GuestMode:
		return ErrGuestModeOff
	case guest && s.Config.Mode != "replay":
		return ErrGuestReplayOnly
	}
	return nil
}

// Session returns the caller's session: the cookie's if it names a live session, otherwise a new
// one the server creates. A client-chosen ID is never stored (no session fixation).
func (s *Service) Session(ctx context.Context, cookie string) (id string, created bool, err error) {
	if ValidSessionID(cookie) {
		var live bool
		err := s.Pool.QueryRow(ctx, `SELECT reset_at IS NULL FROM demo_sessions WHERE id = $1`, cookie).Scan(&live)
		switch {
		case err == nil && live:
			return cookie, false, nil
		case err != nil && !errors.Is(err, pgx.ErrNoRows):
			return "", false, fmt.Errorf("demo: read session: %w", err)
		}
	}
	id, err = s.create(ctx, s.Pool)
	return id, err == nil, err
}

func (s *Service) create(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}) (string, error) {
	id, err := newSessionID()
	if err != nil {
		return "", err
	}
	var got string
	if err := q.QueryRow(ctx, `INSERT INTO demo_sessions (id) VALUES ($1) RETURNING id`, id).Scan(&got); err != nil {
		return "", fmt.Errorf("demo: create session: %w", err)
	}
	return got, nil
}

// admissionLock serializes guest starts, so concurrent starts cannot pass a limit (S29).
const admissionLock int64 = 0x746d5f64656d6f // "tm_demo"

// Admit returns the check investigation.Start runs inside its transaction, before the insert:
// the session is live, and the per-session, global and active-run limits hold.
func (s *Service) Admit(sessionID string) func(ctx context.Context, tx pgx.Tx) error {
	return func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, admissionLock); err != nil {
			return fmt.Errorf("demo: admission lock: %w", err)
		}
		var live bool
		err := tx.QueryRow(ctx, `SELECT reset_at IS NULL FROM demo_sessions WHERE id = $1`, sessionID).Scan(&live)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !live) {
			return ErrUnknownSession
		}
		if err != nil {
			return fmt.Errorf("demo: read session: %w", err)
		}
		if le, err := hourly(ctx, tx, "session_id = $1", []any{sessionID}, s.Config.RunsPerHour,
			"RUNS_PER_HOUR_LIMIT", "this session started %d runs in the last hour (limit %d)"); le != nil || err != nil {
			return errOr(le, err)
		}
		if le, err := hourly(ctx, tx, "session_id IS NOT NULL", nil, s.Config.GlobalRunsPerHour,
			"GLOBAL_RUNS_PER_HOUR_LIMIT", "guests started %d runs in the last hour (limit %d)"); le != nil || err != nil {
			return errOr(le, err)
		}
		var active int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM investigations WHERE session_id IS NOT NULL AND completed_at IS NULL`).Scan(&active); err != nil {
			return fmt.Errorf("demo: count active runs: %w", err)
		}
		if active >= s.Config.MaxActiveRuns {
			return &LimitError{Code: "ACTIVE_RUNS_LIMIT", RetryAfter: time.Minute,
				Message: fmt.Sprintf("%d guest runs are active (limit %d); try again when one finishes", active, s.Config.MaxActiveRuns)}
		}
		return nil
	}
}

func errOr(le *LimitError, err error) error {
	if err != nil {
		return err
	}
	return le
}

// hourly counts the starts matching where in the rolling hour. At the limit it returns a
// LimitError whose RetryAfter is when the oldest start that keeps the count at the limit leaves
// the window.
func hourly(ctx context.Context, tx pgx.Tx, where string, args []any, limit int, code, msg string) (*LimitError, error) {
	window := ` FROM investigations WHERE ` + where + ` AND created_at > now() - interval '1 hour'`
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*)`+window, args...).Scan(&n); err != nil {
		return nil, fmt.Errorf("demo: count runs: %w", err)
	}
	if n < limit {
		return nil, nil
	}
	var secs float64
	q := `SELECT EXTRACT(EPOCH FROM (created_at + interval '1 hour' - now()))` + window +
		fmt.Sprintf(` ORDER BY created_at ASC OFFSET %d LIMIT 1`, n-limit)
	if err := tx.QueryRow(ctx, q, args...).Scan(&secs); err != nil {
		return nil, fmt.Errorf("demo: retry time: %w", err)
	}
	retry := max(time.Duration(secs*float64(time.Second)).Round(time.Second), time.Second)
	return &LimitError{Code: code, RetryAfter: retry, Message: fmt.Sprintf(msg, n, limit)}, nil
}

// Reset marks the session reset and returns a new one. It refuses while the session has an
// active investigation, and deletes nothing.
func (s *Service) Reset(ctx context.Context, sessionID string) (string, error) {
	var fresh string
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE demo_sessions SET reset_at = now() WHERE id = $1 AND reset_at IS NULL`, sessionID)
		if err != nil {
			return fmt.Errorf("demo: reset session: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return ErrUnknownSession
		}
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigations WHERE session_id = $1 AND completed_at IS NULL)`, sessionID).Scan(&active); err != nil {
			return fmt.Errorf("demo: active runs: %w", err)
		}
		if active {
			return ErrActiveRun
		}
		fresh, err = s.create(ctx, tx)
		return err
	})
	return fresh, err
}

// Owns reports whether the investigation was started by this session.
func (s *Service) Owns(ctx context.Context, sessionID, investigationID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigations WHERE id = $1 AND session_id = $2)`,
		investigationID, sessionID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("demo: owner: %w", err)
	}
	return ok, nil
}

// Status is the demo state as it applies to one caller. RunsLeft is nil for an admin.
type Status struct {
	Mode          string
	Guest         bool
	KillSwitch    bool
	RunsPerHour   int
	RunsLeft      *int
	ActiveRuns    int
	MaxActiveRuns int
}

// Status reads the caller's limits. sessionID is ignored for an admin.
func (s *Service) Status(ctx context.Context, sessionID string, guest bool) (Status, error) {
	st := Status{Mode: s.Config.Mode, Guest: guest, KillSwitch: s.Config.KillSwitch,
		RunsPerHour: s.Config.RunsPerHour, MaxActiveRuns: s.Config.MaxActiveRuns}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM investigations WHERE session_id IS NOT NULL AND completed_at IS NULL`).Scan(&st.ActiveRuns); err != nil {
		return Status{}, fmt.Errorf("demo: active runs: %w", err)
	}
	if guest {
		var used int
		if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM investigations WHERE session_id = $1 AND created_at > now() - interval '1 hour'`,
			sessionID).Scan(&used); err != nil {
			return Status{}, fmt.Errorf("demo: runs used: %w", err)
		}
		left := max(s.Config.RunsPerHour-used, 0)
		st.RunsLeft = &left
	}
	return st, nil
}
