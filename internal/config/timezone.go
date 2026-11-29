package config

import (
	"fmt"
	"time"

	"go.yaml.in/yaml/v3"
)

const timezoneYAMLStringTag = "!!str"

// Timezone is the installation-wide IANA timezone used for calendar operations.
type Timezone struct {
	name     string
	location *time.Location
}

// UnmarshalYAML accepts an IANA timezone name for system.timezone.
func (z *Timezone) UnmarshalYAML(node *yaml.Node) error {
	if node.ShortTag() != timezoneYAMLStringTag {
		return fmt.Errorf("system.timezone must be an IANA timezone name")
	}
	if node.Value == "" {
		return fmt.Errorf("system.timezone must not be empty")
	}
	if node.Value == "Local" {
		return fmt.Errorf("system.timezone must not be Local")
	}

	location, err := time.LoadLocation(node.Value)
	if err != nil {
		return fmt.Errorf("system.timezone %q is not a valid IANA timezone: %w", node.Value, err)
	}

	z.name = node.Value
	z.location = location
	return nil
}

// Name returns the effective timezone name, defaulting to UTC when unset.
func (z Timezone) Name() string {
	if z.name == "" {
		return time.UTC.String()
	}
	return z.name
}

// Location returns the effective timezone location, defaulting to UTC when unset.
func (z Timezone) Location() *time.Location {
	if z.location == nil {
		return time.UTC
	}
	return z.location
}
