package markdown

import (
	"strings"
	"testing"
	"text/template"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderer(t *testing.T) {
	_, err := NewRenderer("{{", nil)
	require.Error(t, err)
	renderer, err := NewRenderer("# {{upper .title}}\n{{code .id}}\n{{.body}}", template.FuncMap{"upper": strings.ToUpper})
	require.NoError(t, err)

	for _, tc := range []struct {
		name string
		data map[string]string
		want string
	}{
		{"markdown", map[string]string{"title": "test", "id": "a`b", "body": "**ok** {{.title}}"}, "# TEST\n``a`b``\n**ok** {{.title}}"},
		{"missing key", map[string]string{"title": "test"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := renderer.Render(tc.data)
			if tc.want == "" {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}
