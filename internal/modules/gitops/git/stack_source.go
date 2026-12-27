package git

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
)

// StackSourceID identifies the tracked stack list across commits and credential changes.
func StackSourceID(spec config.GitOpsSpec) string {
	source := RepositoryIdentifier(spec.Git.Repository) + "\x00" + spec.Git.Branch + "\x00" + spec.Stacks.File
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}
