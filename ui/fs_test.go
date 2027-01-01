package ui

import (
	"bytes"
	"io/fs"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEmbeddedUIContainsEveryDistFile(t *testing.T) {
	// Walk the build output so files excluded by go:embed are visible to the test.
	dist := os.DirFS("dist")
	err := fs.WalkDir(dist, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		want, err := fs.ReadFile(dist, path)
		if err != nil {
			return err
		}
		got, err := fs.ReadFile(FS, path)
		require.NoErrorf(t, err, "missing embedded UI file %s", path)
		require.Truef(t, bytes.Equal(want, got), "embedded UI file %s differs from dist", path)
		return nil
	})
	require.NoError(t, err)
}
