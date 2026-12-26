package compose

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// SecurityOptions holds the supported service security_opt settings.
type SecurityOptions struct {
	// NoNewPrivileges prevents privilege gains across exec.
	NoNewPrivileges bool `json:"no_new_privileges,omitempty"`
	// DisableAppArmor disables Docker's AppArmor profile for this service.
	DisableAppArmor bool `json:"disable_apparmor,omitempty"`
	// SeccompFile is a profile path relative to the Compose file.
	SeccompFile string `json:"seccomp_file,omitempty"`
	// SeccompDigest participates in desired state without storing the profile in snapshots.
	SeccompDigest string `json:"seccomp_digest,omitempty"`
	// SeccompProfile is the raw JSON loaded from the same revision as the service.
	SeccompProfile []byte `json:"-"`
}

func (s *SecurityOptions) UnmarshalYAML(node *yaml.Node) error {
	// Decoding into []string silently drops null list items.
	var entries []*string
	if err := node.Decode(&entries); err != nil {
		return fmt.Errorf("security_opt: expected a list of strings: %w", err)
	}
	for _, entry := range entries {
		if entry == nil {
			return fmt.Errorf("security_opt: expected a string, got null")
		}
		if err := s.add(*entry); err != nil {
			return err
		}
	}
	return nil
}

func (s *SecurityOptions) add(entry string) error {
	key, value, hasValue := strings.Cut(entry, "=")
	if !hasValue {
		key, value, hasValue = strings.Cut(entry, ":")
	}
	switch key {
	case "no-new-privileges":
		if s.NoNewPrivileges || (hasValue && value != "true") {
			return fmt.Errorf("security_opt: expected a single no-new-privileges or no-new-privileges=true")
		}
		s.NoNewPrivileges = true
	case "apparmor":
		if s.DisableAppArmor || value != "unconfined" {
			return fmt.Errorf("security_opt: expected a single apparmor=unconfined")
		}
		s.DisableAppArmor = true
	case "seccomp":
		if s.SeccompFile != "" || !filepath.IsLocal(value) || value == "unconfined" || value == "default" {
			return fmt.Errorf("security_opt: expected a single relative seccomp profile path")
		}
		s.SeccompFile = value
	default:
		return fmt.Errorf("security_opt: unsupported option")
	}
	return nil
}

// Only the loaded profile identifies the policy. Keep its source path in
// the original definition for deployment history and YAML export.
func (s *SecurityOptions) forDigest() *SecurityOptions {
	if s == nil || s.SeccompDigest == "" {
		return s
	}
	opts := *s
	opts.SeccompFile = ""
	return &opts
}

func (s SecurityOptions) MarshalYAML() (any, error) {
	var entries []string
	if s.NoNewPrivileges {
		entries = append(entries, "no-new-privileges")
	}
	if s.DisableAppArmor {
		entries = append(entries, "apparmor=unconfined")
	}
	if s.SeccompFile != "" {
		entries = append(entries, "seccomp="+s.SeccompFile)
	}
	return entries, nil
}

func (l *fileLoader) loadSeccompProfiles(ctx context.Context, baseDir string, services Services) error {
	for _, service := range services {
		opts := service.SecurityOpt
		if opts == nil || opts.SeccompFile == "" {
			continue
		}
		profile, err := l.fileReader(ctx, resolveResourceFilePath(baseDir, opts.SeccompFile))
		if err != nil {
			return fmt.Errorf("services.%s.security_opt: read seccomp profile: %w", service.Name, err)
		}
		var header struct {
			DefaultAction string `json:"defaultAction"`
		}
		if err = json.Unmarshal(profile, &header); err != nil || header.DefaultAction == "" {
			return fmt.Errorf("services.%s.security_opt: expected a JSON seccomp profile with defaultAction", service.Name)
		}
		opts.SeccompProfile = profile
		opts.SeccompDigest = fmt.Sprintf("%x", sha256.Sum256(profile))
	}
	return nil
}
