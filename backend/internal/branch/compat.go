package branch

import (
	"context"
	"fmt"
	"strings"

	"timemachine/backend/internal/repository"
)

// Compatibility says whether candidate can replace the failing commit as the one factor that
// differs. The recorded fixture applies only to the same database shape, so a commit whose
// migrations differ is not run (the comparison would change two factors, A33.16). It returns a
// reason when the branch is incompatible, and "" when it is compatible. An unreadable repository
// is an error: the caller retries, and never reports it as a result about the branch.
func Compatibility(ctx context.Context, repoDir, migrationsDir, failing, candidate string) (string, error) {
	want, err := repository.TreeDigest(ctx, repoDir, failing, migrationsDir)
	if err != nil {
		return "", fmt.Errorf("branch: migrations of the failing commit: %w", err)
	}
	got, err := repository.TreeDigest(ctx, repoDir, candidate, migrationsDir)
	if err != nil {
		if unknownObject(err) {
			return fmt.Sprintf("commit %s is not in the repository", short(candidate)), nil
		}
		return "", fmt.Errorf("branch: migrations of the branch commit: %w", err)
	}
	if want != got {
		return fmt.Sprintf("%s differs between %s and %s", migrationsDir, short(candidate), short(failing)), nil
	}
	return "", nil
}

// unknownObject recognizes git's refusal of a commit id the repository does not have.
func unknownObject(err error) bool {
	s := err.Error()
	return strings.Contains(s, "Not a valid object name") || strings.Contains(s, "not a tree object")
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
