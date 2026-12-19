package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnvironmentValidation(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"", "value"},
		{"BAD=NAME", "value"},
		{"1BAD", "value"},
		{"VAR", "a\x00b"},
		{"VAR", "env://"},
		{"VAR", "env://TWO WORDS"},
		{"VAR", "op://vault/item"},
		{"VAR", "op://vault//field"},
	} {
		c := Config{Command: []string{"cat"}, Env: environment{tc.name: tc.value}}

		err := c.Validate()

		require.ErrorContains(t, err, "env")
	}
}

func TestEnvironmentPerInvocation(t *testing.T) {
	c := Config{Command: []string{"my-agent", "{args}"}, Env: environment{
		"KEY":   "env://ESSAI_TEST_SOURCE",
		"URL":   "https://example.test/?key=$KEY",
		"EMPTY": "",
	}}
	require.NoError(t, c.Validate())

	for _, value := range []string{"a=b c", "second"} {
		t.Setenv("ESSAI_TEST_SOURCE", value)

		_, err := c.Run(t.Context(), func(_ context.Context, command []string, stdin string, env ...string) (string, error) {
			assert.Equal(t, []string{"my-agent", "arg with spaces"}, command)
			assert.Equal(t, "prompt", stdin)
			assert.ElementsMatch(t, []string{"KEY=" + value, "URL=https://example.test/?key=$KEY", "EMPTY="}, env)
			return "ok", nil
		}, "prompt", "arg with spaces")

		require.NoError(t, err)
		assert.Equal(t, "env://ESSAI_TEST_SOURCE", c.Env["KEY"])
	}
}
