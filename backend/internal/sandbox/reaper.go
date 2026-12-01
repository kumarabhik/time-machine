package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// RunRef identifies one generation of a run.
type RunRef struct {
	RunID      string
	Generation int
}

// ReapReport lists what a reaper pass removed.
type ReapReport struct {
	Runs      []RunRef
	Databases []string
}

// Reap removes sandbox resources of every run generation that is not active (a worker died, a
// lease expired, a cleanup failed). active is decided from the job table by the caller, never
// from the sandbox itself (S06, §33.10). A database named run_<id>_g<gen> is dropped when that
// generation is inactive.
//
// Only resources of owner are considered: containers and networks labelled tm.owner=<owner>, and
// databases named with OwnerTag(owner). Another instance's runs, or a test suite's, sharing the
// same Docker daemon or database server are never touched (ERR-028).
func (d Docker) Reap(ctx context.Context, c *Cloner, dbContainer, owner string, active func(RunRef) bool) (ReapReport, error) {
	var rep ReapReport
	if owner == "" {
		return rep, errors.New("sandbox: refusing to reap without an owner")
	}
	tag := OwnerTag(owner)
	seen := map[RunRef]bool{}
	for _, kind := range [][]string{{"ps", "-a"}, {"network", "ls"}} {
		args := append(append([]string{}, kind...), "--filter", "label="+LabelRun, "--filter", "label="+LabelOwner+"="+owner,
			"--format", `{{.Label "`+LabelRun+`"}} {{.Label "`+LabelGeneration+`"}}`)
		out, err := d.Run(ctx, nil, args...)
		if err != nil {
			return rep, err
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			f := strings.Fields(line)
			if len(f) != 2 {
				continue
			}
			gen, err := strconv.Atoi(f[1])
			if err != nil || !validRunID(f[0]) {
				continue // not ours to interpret: leave it for an operator
			}
			seen[RunRef{f[0], gen}] = true
		}
	}
	var errs []error
	for ref := range seen {
		if active(ref) {
			continue
		}
		if err := d.CleanupRun(ctx, ref.RunID, ref.Generation, dbContainer); err != nil {
			errs = append(errs, err)
			continue
		}
		rep.Runs = append(rep.Runs, ref)
	}

	if c != nil {
		// Databases and roles: a restore that died between CREATE ROLE and CREATE DATABASE leaves a
		// role with no database (X04 S10, ERR-061). Drop removes either, IF EXISTS.
		rows, err := c.Admin.Query(ctx, `SELECT datname FROM pg_database WHERE datname LIKE $1
			UNION SELECT rolname FROM pg_roles WHERE rolname LIKE $1`, "run\\_"+tag+"\\_%")
		if err != nil {
			return rep, errors.Join(append(errs, err)...)
		}
		var names []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				rows.Close()
				return rep, err
			}
			names = append(names, n)
		}
		rows.Close()
		for _, name := range names {
			ref, ok := parseCloneName("run_" + strings.TrimPrefix(name, "run_"+tag+"_"))
			if !ok || active(ref) {
				continue
			}
			if err := c.Drop(ctx, Clone{Database: name, Role: name}); err != nil {
				errs = append(errs, err)
				continue
			}
			rep.Databases = append(rep.Databases, name)
		}
	}
	return rep, errors.Join(errs...)
}

// parseCloneName reads run_<runID>_g<gen> (the name replayengine gives each clone).
func parseCloneName(name string) (RunRef, bool) {
	rest, ok := strings.CutPrefix(name, "run_")
	if !ok {
		return RunRef{}, false
	}
	i := strings.LastIndex(rest, "_g")
	if i <= 0 {
		return RunRef{}, false
	}
	gen, err := strconv.Atoi(rest[i+2:])
	if err != nil || gen < 0 || !validRunID(rest[:i]) {
		return RunRef{}, false
	}
	return RunRef{RunID: rest[:i], Generation: gen}, true
}

// String is used in logs.
func (r RunRef) String() string { return fmt.Sprintf("%s/g%d", r.RunID, r.Generation) }

// OwnerTag is the short, name-safe form of an owner put in front of clone names:
// run_<tag>_<runID>_g<gen>. "" for no owner.
func OwnerTag(owner string) string {
	if owner == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(owner))
	return "o" + hex.EncodeToString(sum[:])[:8]
}
