package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInputIsOneArgument(t *testing.T) {
	c := Config{Command: []string{"pi", "--print", "{input}"}}
	prompt := "a 'quoted' value\n$(echo hello) {input}"

	a, err := c.Run(t.Context(), func(_ context.Context, args []string, stdin string, _ ...string) (string, error) {
		assert.Empty(t, stdin)
		assert.Equal(t, []string{"pi", "--print", prompt}, args)
		return "ok\n", nil
	}, prompt)

	require.NoError(t, err)
	assert.Equal(t, "ok", a.Response)
	assert.Nil(t, a.Tools)
	assert.Equal(t, "{input}", c.Command[2])
}

func TestJSONAgent(t *testing.T) {
	c := Config{Command: []string{"my-agent"}, Output: "json"}

	a, err := c.Run(t.Context(), func(_ context.Context, args []string, stdin string, _ ...string) (string, error) {
		assert.Equal(t, "line 1\nline 2\n", stdin)
		assert.Equal(t, c.Command, args)
		return `{"response":"hello","cost":0.03,"tools":["read"],"input_tokens":12,"output_tokens":1}`, nil
	}, "line 1\nline 2\n")

	require.NoError(t, err)
	assert.Equal(t, "hello", a.Response)
	require.NotNil(t, a.Cost)
	assert.InDelta(t, 0.03, *a.Cost, 0.0001)
	assert.Equal(t, []string{"read"}, a.Tools)
	assert.EqualValues(t, 12, a.InputTokens)
	assert.EqualValues(t, 1, a.OutputTokens)
}

func TestCodexEvents(t *testing.T) {
	a, err := decodeCodex(`{"type":"thread.started"}
{"type":"turn.started"}
{"type":"item.completed","item":{"type":"agent_message","text":"Checking..."}}
{"type":"item.started","item":{"type":"command_execution"}}
{"type":"item.completed","item":{"type":"command_execution"}}
{"type":"item.completed","item":{"type":"mcp_tool_call","tool":"read"}}
{"type":"item.completed","item":{"type":"agent_message","text":"Done"}}
{"type":"turn.completed","usage":{"input_tokens":71,"output_tokens":2}}`)

	require.NoError(t, err)
	assert.Equal(t, "Done", a.Response)
	assert.Equal(t, []string{"command_execution", "read"}, a.Tools)
	assert.EqualValues(t, 71, a.InputTokens)
	assert.EqualValues(t, 2, a.OutputTokens)
	assert.Nil(t, a.Cost)
}

func TestDockerAgentEvents(t *testing.T) {
	a, err := decodeDockerAgent(`{"type":"stream_started"}
{"type":"tool_call","tool_call":{"function":{"name":"list"}}}
{"type":"token_usage","usage":{"input_tokens":7,"output_tokens":4,"cost":0.1}}
{"type":"agent_choice_reasoning","content":"ignored"}
{"type":"agent_choice","content":"Hello"}
{"type":"agent_choice","content":"!"}
{"type":"token_usage","usage":{"input_tokens":10,"output_tokens":2,"cost":0.2}}
{"type":"token_usage","usage":{"snapshot_only":true,"output_tokens":6,"cost":0.2}}
{"type":"stream_stopped"}`)

	require.NoError(t, err)
	assert.Equal(t, "Hello!", a.Response)
	assert.Equal(t, []string{"list"}, a.Tools)
	assert.EqualValues(t, 17, a.InputTokens)
	assert.EqualValues(t, 6, a.OutputTokens)
	require.NotNil(t, a.Cost)
	assert.InDelta(t, 0.2, *a.Cost, 0.0001)
}

func TestInvalidOutput(t *testing.T) {
	for _, tc := range []struct{ format, input, detail string }{
		{"codex", `{"type":"turn.failed","error":{"message":"bad model"}}`, "bad model"},
		{"codex", `{"type":"turn.started"}`, "turn.completed"},
		{"docker-agent", `{"type":"error","error":"run failed"}`, "run failed"},
		{"docker-agent", `{"type":"agent_choice","content":"ok"}`, "stream_stopped"},
		{"json", `{"other":1}`, "missing response"},
		{"json", `{"response":"hi","cost":-1}`, "negative usage"},
		{"json", `not JSON`, "invalid character"},
	} {
		t.Run(tc.detail, func(t *testing.T) {
			c := Config{Command: []string{"stub"}, Output: tc.format}

			_, err := c.Run(t.Context(), func(context.Context, []string, string, ...string) (string, error) { return tc.input, nil }, "hi")

			require.ErrorContains(t, err, tc.detail)
		})
	}
}
