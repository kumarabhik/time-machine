package ledger

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Anchors writes the ledger's head hash to append-only files outside the database (design
// A33.17). One file per investigation, one JSON line per anchor. Someone who rewrites the whole
// chain in the database can recompute every hash, but not the line already written here.
// The folder is only as trustworthy as the host: copy the printed head hash somewhere you
// control (a commit, a ticket) for a stronger anchor.
type Anchors struct {
	Dir string
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Anchor is one line of an anchor file.
type Anchor struct {
	InvestigationID string    `json:"investigation_id"`
	HeadKey         string    `json:"head_key"`
	HeadHash        string    `json:"head_hash"`
	Entries         int       `json:"entries"`
	AnchoredAt      time.Time `json:"anchored_at"`
	// Location is the file name inside the anchor folder.
	Location string `json:"-"`
}

var anchorID = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

func (a *Anchors) path(investigationID string) (string, error) {
	if !anchorID.MatchString(investigationID) {
		return "", fmt.Errorf("ledger: bad investigation id %q", investigationID)
	}
	return filepath.Join(a.Dir, investigationID+".jsonl"), nil
}

// Read returns the anchors written for an investigation, oldest first. No file is no anchor;
// a line that does not parse or does not describe this investigation is an error.
func (a *Anchors) Read(investigationID string) ([]Anchor, error) {
	p, err := a.path(investigationID)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ledger: open anchors: %w", err)
	}
	defer func() { _ = f.Close() }()
	var out []Anchor
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		var an Anchor
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&an); err != nil {
			return nil, fmt.Errorf("ledger: anchor line %d: %w", line, err)
		}
		if an.InvestigationID != investigationID {
			return nil, fmt.Errorf("ledger: anchor line %d is for %q", line, an.InvestigationID)
		}
		if _, ok := keyNumber(an.HeadKey); !ok || !hashPattern.MatchString(an.HeadHash) || an.Entries < 1 {
			return nil, fmt.Errorf("ledger: anchor line %d is malformed", line)
		}
		an.Location = filepath.Base(p)
		out = append(out, an)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("ledger: read anchors: %w", err)
	}
	return out, nil
}

var hashPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (a *Anchors) write(an Anchor) (Anchor, error) {
	p, err := a.path(an.InvestigationID)
	if err != nil {
		return Anchor{}, err
	}
	if err := os.MkdirAll(a.Dir, 0o750); err != nil {
		return Anchor{}, fmt.Errorf("ledger: anchor folder: %w", err)
	}
	now := time.Now
	if a.Now != nil {
		now = a.Now
	}
	an.AnchoredAt = now().UTC()
	line, err := json.Marshal(an)
	if err != nil {
		return Anchor{}, fmt.Errorf("ledger: anchor: %w", err)
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return Anchor{}, fmt.Errorf("ledger: open anchors: %w", err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return Anchor{}, fmt.Errorf("ledger: write anchor: %w", err)
	}
	// An anchor that is not on disk yet is no anchor: report failure unless it is synced.
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return Anchor{}, fmt.Errorf("ledger: sync anchor: %w", err)
	}
	if err := f.Close(); err != nil {
		return Anchor{}, fmt.Errorf("ledger: close anchor: %w", err)
	}
	an.Location = filepath.Base(p)
	return an, nil
}
