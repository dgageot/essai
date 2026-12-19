package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"
)

// events decodes a stream of JSON values. It stops after the first error.
func events[T any](stream string) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		dec := json.NewDecoder(strings.NewReader(stream))

		for {
			var event T
			err := dec.Decode(&event)
			if errors.Is(err, io.EOF) {
				return
			}

			if !yield(event, err) || err != nil {
				return
			}
		}
	}
}

type codexEvent struct {
	Type string `json:"type"`
	Item struct {
		Type string `json:"type"`
		Text string `json:"text"`
		Tool string `json:"tool"`
	} `json:"item"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	Usage Usage `json:"usage"`
}

// decodeCodex reads the events of `codex exec --json`.
// The response is the last agent message. The last turn must complete.
func decodeCodex(stdout string) (Answer, error) {
	answer := Answer{Tools: []string{}}
	completed := false

	for event, err := range events[codexEvent](stdout) {
		if err != nil {
			return Answer{}, err
		}

		switch event.Type {
		case "item.completed":
			switch item := event.Item; item.Type {
			case "agent_message":
				answer.Response = item.Text
			case "mcp_tool_call", "dynamic_tool_call":
				answer.Tools = append(answer.Tools, item.Tool)
			case "command_execution", "file_change", "web_search", "collab_tool_call":
				answer.Tools = append(answer.Tools, item.Type)
			}
		case "turn.failed":
			return Answer{}, fmt.Errorf("turn failed: %s", event.Error.Message)
		case "turn.started":
			completed = false
		case "turn.completed":
			completed, answer.Usage = true, event.Usage
		}
	}

	if !completed {
		return Answer{}, errors.New("missing turn.completed")
	}

	return answer, nil
}

type dockerAgentEvent struct {
	Type     string `json:"type"`
	Content  string `json:"content"`
	Error    string `json:"error"`
	ToolCall struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tool_call"`
	Usage struct {
		Usage

		// SnapshotOnly marks an event that refreshes totals without a new model response.
		SnapshotOnly bool `json:"snapshot_only"`
	} `json:"usage"`
}

// decodeDockerAgent reads the events of `docker agent run --exec --json`.
// The response is the concatenation of the streamed chunks.
func decodeDockerAgent(stdout string) (Answer, error) {
	answer := Answer{Tools: []string{}}
	var response strings.Builder
	completed := false

	for event, err := range events[dockerAgentEvent](stdout) {
		if err != nil {
			return Answer{}, err
		}

		switch event.Type {
		case "agent_choice":
			response.WriteString(event.Content)
		case "tool_call":
			answer.Tools = append(answer.Tools, event.ToolCall.Function.Name)
		case "token_usage":
			usage := event.Usage
			answer.Cost = usage.Cost

			if !usage.SnapshotOnly {
				answer.InputTokens += usage.InputTokens
				answer.OutputTokens += usage.OutputTokens
			}
		case "error":
			return Answer{}, errors.New(event.Error)
		case "stream_started":
			completed = false
		case "stream_stopped":
			completed = true
		}
	}

	if !completed {
		return Answer{}, errors.New("missing stream_stopped")
	}

	answer.Response = response.String()
	return answer, nil
}
