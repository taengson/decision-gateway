package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode"
)

const (
	maxUsageJSONBytes = 4 << 20
	maxSSELineBytes   = 256 << 10
	maxSSEEventBytes  = 256 << 10
	maxTokenCount     = uint64(1_000_000_000_000)
)

type responseUsage struct {
	Model        string
	Known        bool
	InputTokens  uint64
	OutputTokens uint64
	TotalTokens  uint64
}

// usageBody inspects response metadata while returning the original bytes
// unchanged. JSON capture is bounded; SSE parsing retains only one event.
type usageBody struct {
	io.ReadCloser
	contentType string
	onUsage     func(responseUsage)
	json        []byte
	jsonTooBig  bool
	line        []byte
	dropLine    bool
	event       []byte
	dropEvent   bool
	usage       responseUsage
	finished    bool
}

func (b *usageBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		if strings.EqualFold(strings.TrimSpace(strings.Split(b.contentType, ";")[0]), "text/event-stream") {
			b.feedSSE(p[:n])
		} else if !b.jsonTooBig {
			if len(b.json)+n > maxUsageJSONBytes {
				wipe(b.json)
				b.json = nil
				b.jsonTooBig = true
			} else {
				b.json = append(b.json, p[:n]...)
			}
		}
	}
	if err == io.EOF {
		b.finish()
	}
	return n, err
}

func (b *usageBody) finish() {
	if b.finished {
		return
	}
	b.finished = true
	if strings.EqualFold(strings.TrimSpace(strings.Split(b.contentType, ";")[0]), "text/event-stream") {
		if !b.dropLine && len(b.line) > 0 {
			b.consumeSSELine(b.line)
		}
		wipe(b.line)
		b.line = nil
		b.consumeSSELine(nil)
		return
	}
	if !b.jsonTooBig && len(b.json) > 0 {
		b.mergeJSON(b.json)
		wipe(b.json)
		b.json = nil
	}
}

func (b *usageBody) Close() error {
	wipe(b.json)
	wipe(b.line)
	wipe(b.event)
	b.json, b.line, b.event = nil, nil, nil
	return b.ReadCloser.Close()
}

func wipe(data []byte) {
	for i := range data {
		data[i] = 0
	}
}

func (b *usageBody) feedSSE(data []byte) {
	for len(data) > 0 {
		newline := bytes.IndexByte(data, '\n')
		if b.dropLine {
			if newline < 0 {
				return
			}
			data = data[newline+1:]
			b.dropLine = false
			wipe(b.line)
			continue
		}
		line := data
		if newline >= 0 {
			line = data[:newline]
		}
		if len(b.line)+len(line) > maxSSELineBytes {
			b.dropLine = true
			wipe(b.line)
			b.line = b.line[:0]
		} else {
			b.line = append(b.line, line...)
		}
		if newline < 0 {
			return
		}
		if !b.dropLine {
			b.consumeSSELine(b.line)
			wipe(b.line)
			b.line = b.line[:0]
		}
		data = data[newline+1:]
	}
}

func (b *usageBody) consumeSSELine(line []byte) {
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	if len(line) == 0 {
		if !b.dropEvent && len(b.event) > 0 {
			b.mergeJSON(b.event)
		}
		wipe(b.event)
		b.event = b.event[:0]
		b.dropEvent = false
		return
	}
	if !bytes.HasPrefix(line, []byte("data:")) || b.dropEvent {
		return
	}
	value := line[len("data:"):]
	if len(value) > 0 && value[0] == ' ' {
		value = value[1:]
	}
	if len(b.event)+len(value)+1 > maxSSEEventBytes {
		b.dropEvent = true
		wipe(b.event)
		b.event = b.event[:0]
		return
	}
	if len(b.event) > 0 {
		b.event = append(b.event, '\n')
	}
	b.event = append(b.event, value...)
}

func (b *usageBody) mergeJSON(data []byte) {
	var message struct {
		Model         string          `json:"model"`
		ModelVersion  string          `json:"modelVersion"`
		Usage         json.RawMessage `json:"usage"`
		UsageMetadata json.RawMessage `json:"usageMetadata"`
		Message       struct {
			Model string          `json:"model"`
			Usage json.RawMessage `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(data, &message) != nil {
		return
	}
	model := message.Model
	if model == "" {
		model = message.Message.Model
	}
	if model == "" {
		model = message.ModelVersion
	}
	if model != "" {
		if clean := cleanModel(model); clean != "" {
			b.usage.Model = clean
		}
	}
	raw := message.Usage
	if len(raw) == 0 {
		raw = message.Message.Usage
	}
	if len(raw) == 0 {
		raw = message.UsageMetadata
	}
	b.mergeUsage(raw)
}

func (b *usageBody) mergeUsage(raw json.RawMessage) {
	if len(raw) == 0 || string(raw) == "null" {
		b.publish()
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		b.publish()
		return
	}
	input, hasInput := tokenField(fields, "prompt_tokens", "input_tokens", "promptTokenCount")
	output, hasOutput := tokenField(fields, "completion_tokens", "output_tokens", "candidatesTokenCount")
	total, hasTotal := tokenField(fields, "total_tokens", "totalTokenCount")
	if hasInput {
		b.usage.InputTokens = input
	}
	if hasOutput {
		b.usage.OutputTokens = output
	}
	if hasTotal {
		b.usage.TotalTokens = total
	} else if hasInput || hasOutput {
		b.usage.TotalTokens = b.usage.InputTokens + b.usage.OutputTokens
	}
	if hasInput || hasOutput || hasTotal {
		b.usage.Known = true
	}
	b.publish()
}

func tokenField(fields map[string]json.RawMessage, names ...string) (uint64, bool) {
	for _, name := range names {
		raw, ok := fields[name]
		if !ok {
			continue
		}
		var value uint64
		if json.Unmarshal(raw, &value) == nil && value <= maxTokenCount {
			return value, true
		}
	}
	return 0, false
}

func cleanModel(model string) string {
	model = strings.TrimSpace(model)
	if len(model) == 0 || len(model) > 128 {
		return ""
	}
	for _, r := range model {
		if unicode.IsControl(r) {
			return ""
		}
	}
	return model
}

func (b *usageBody) publish() {
	if b.onUsage != nil && (b.usage.Known || b.usage.Model != "") {
		b.onUsage(b.usage)
	}
}
