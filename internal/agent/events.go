package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

func events[T any](s string, consume func(T) error) error {
	dec := json.NewDecoder(strings.NewReader(s))
	for {
		var event T
		err := dec.Decode(&event)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := consume(event); err != nil {
			return err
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

func decodeCodex(s string) (Answer, error) {
	a := Answer{Tools: []string{}}
	complete := false
	err := events(s, func(e codexEvent) error {
		switch e.Type {
		case "item.completed":
			switch e.Item.Type {
			case "agent_message":
				a.Response = e.Item.Text
			case "mcp_tool_call", "dynamic_tool_call":
				a.Tools = append(a.Tools, e.Item.Tool)
			case "command_execution", "file_change", "web_search", "collab_tool_call":
				a.Tools = append(a.Tools, e.Item.Type)
			}
		case "turn.failed":
			return fmt.Errorf("turn failed: %s", e.Error.Message)
		case "turn.started":
			complete = false
		case "turn.completed":
			complete, a.Usage = true, e.Usage
		}
		return nil
	})
	if err == nil && !complete {
		err = errors.New("missing turn.completed")
	}
	return a, err
}

type dockerEvent struct {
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

		Snapshot bool `json:"snapshot_only"`
	} `json:"usage"`
}

func decodeDockerAgent(s string) (Answer, error) {
	a := Answer{Tools: []string{}}
	var response strings.Builder
	complete := false
	err := events(s, func(e dockerEvent) error {
		switch e.Type {
		case "agent_choice":
			response.WriteString(e.Content)
		case "tool_call":
			a.Tools = append(a.Tools, e.ToolCall.Function.Name)
		case "token_usage":
			a.Cost = e.Usage.Cost
			if !e.Usage.Snapshot {
				a.InputTokens += e.Usage.InputTokens
				a.OutputTokens += e.Usage.OutputTokens
			}
		case "error":
			return errors.New(e.Error)
		case "stream_started":
			complete = false
		case "stream_stopped":
			complete = true
		}
		return nil
	})
	if err == nil && !complete {
		err = errors.New("missing stream_stopped")
	}
	a.Response = response.String()
	return a, err
}
