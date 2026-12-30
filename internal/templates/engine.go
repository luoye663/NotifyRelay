// Package templates implements safe message template compilation and rendering.
package templates

import (
	"encoding/json"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	texttemplate "text/template"
	"text/template/parse"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
)

const HardOutputBytes = 1 << 20

var locationPattern = regexp.MustCompile(`template: [^:]+:(\d+):(\d+):\s*`)

type TemplateMessage struct {
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	Content       string         `json:"content"`
	ContentFormat string         `json:"content_format"`
	Level         string         `json:"level"`
	Source        string         `json:"source"`
	GroupKey      string         `json:"group_key,omitempty"`
	RouteKey      string         `json:"route_key"`
	URL           string         `json:"url"`
	Tags          []string       `json:"tags"`
	Metadata      map[string]any `json:"metadata"`
	CreatedAt     time.Time      `json:"created_at"`
	ScheduledAt   time.Time      `json:"scheduled_at"`
}

type DigestContext struct {
	Key                     string
	WindowStart, WindowEnd  time.Time
	TotalCount, StoredCount int
	DroppedCount            int
	Items                   []TemplateMessage
}

type Draft struct {
	Format              string               `json:"format"`
	SubjectTemplate     string               `json:"subject_template"`
	TitleTemplate       string               `json:"title_template"`
	BodyTemplate        string               `json:"body_template"`
	ExtraTemplateFields map[string]string    `json:"extra_template_fields"`
	VariableDefinitions []VariableDefinition `json:"variable_definitions"`
}

type VariableDefinition struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Required   bool   `json:"required"`
	HasDefault bool   `json:"has_default"`
	Default    any    `json:"default,omitempty"`
}

var builtinMessageFields = map[string]bool{
	"ID": true, "Title": true, "Content": true, "ContentFormat": true,
	"Level": true, "Source": true, "RouteKey": true, "URL": true,
	"Tags": true, "Metadata": true, "CreatedAt": true, "ScheduledAt": true,
	"Key": true, "WindowStart": true, "WindowEnd": true, "TotalCount": true,
	"StoredCount": true, "DroppedCount": true, "Items": true,
}

type templateProgram interface{ Execute(io.Writer, any) error }

type component struct {
	program  templateProgram
	contexts *sync.Pool
}

type boundTemplate struct {
	program templateProgram
	message TemplateMessage
}

type compiled struct {
	source               Draft
	subject, title, body component
	extra                map[string]component
}

type templateKey struct {
	id      string
	version int
}

type Engine struct {
	mu       sync.RWMutex
	cache    map[templateKey]*compiled
	location *time.Location
}

func NewEngine(location *time.Location) *Engine {
	if location == nil {
		location = time.UTC
	}
	return &Engine{cache: make(map[templateKey]*compiled), location: location}
}

func (e *Engine) SetLocation(location *time.Location) {
	if location == nil {
		location = time.UTC
	}
	e.mu.Lock()
	e.location = location
	clear(e.cache)
	e.mu.Unlock()
}

func (e *Engine) currentLocation() *time.Location {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.location
}

// 同一版本可能正在校验尚未提交的草稿。只比较影响编译的源码，
// 变量声明在每次渲染时按传入的快照校验，无需序列化整份草稿。
func (c *compiled) matches(d Draft) bool {
	return c != nil && c.source.Format == d.Format && c.source.SubjectTemplate == d.SubjectTemplate &&
		c.source.TitleTemplate == d.TitleTemplate && c.source.BodyTemplate == d.BodyTemplate &&
		maps.Equal(c.source.ExtraTemplateFields, d.ExtraTemplateFields)
}

func (e *Engine) Compile(id string, version int, draft Draft) (*compiled, error) {
	key := templateKey{id, version}
	e.mu.RLock()
	item, location := e.cache[key], e.location
	e.mu.RUnlock()
	if item.matches(draft) {
		return item, nil
	}
	item = &compiled{source: draft, extra: make(map[string]component, len(draft.ExtraTemplateFields))}
	item.source.ExtraTemplateFields = maps.Clone(draft.ExtraTemplateFields)
	item.source.VariableDefinitions = nil
	funcs := baseFuncs(location)
	parse := func(name, source string) (component, error) {
		if source == "" {
			return component{}, nil
		}
		// 含上下文函数的模板只克隆后执行，避免在原 HTML 模板执行后再 Clone。
		var c component
		if strings.Contains(source, "metadata") || strings.Contains(source, "hasTag") {
			c.contexts = new(sync.Pool)
		}
		var err error
		if draft.Format == "html" {
			c.program, err = htmltemplate.New(name).Option("missingkey=error").Funcs(htmltemplate.FuncMap(funcs)).Parse(source)
		} else {
			c.program, err = texttemplate.New(name).Option("missingkey=error").Funcs(texttemplate.FuncMap(funcs)).Parse(source)
		}
		return c, err
	}
	var err error
	if item.subject, err = parse("subject", draft.SubjectTemplate); err != nil {
		return nil, sanitize(err)
	}
	if item.title, err = parse("title", draft.TitleTemplate); err != nil {
		return nil, sanitize(err)
	}
	if item.body, err = parse("body", draft.BodyTemplate); err != nil {
		return nil, sanitize(err)
	}
	for name, source := range draft.ExtraTemplateFields {
		if strings.TrimSpace(name) == "" {
			return nil, errors.New("template: extra field name is empty")
		}
		item.extra[name], err = parse("extra."+name, source)
		if err != nil {
			return nil, sanitize(err)
		}
	}
	if version <= 0 || id == "" {
		return item, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// 编译期间时区可能发生改变。旧请求仍用旧快照，后续请求按新时区编译。
	if location == e.location {
		if existing := e.cache[key]; existing.matches(draft) {
			return existing, nil
		}
		if len(e.cache) >= 256 {
			for k := range e.cache {
				delete(e.cache, k)
				break
			}
		}
		e.cache[key] = item
	}
	return item, nil
}

func (e *Engine) Render(id string, version int, draft Draft, message TemplateMessage) (providers.TemplateOutput, error) {
	// 多个通道的内置纯文本模板只透传标题和正文。严格核对源码和声明，
	// 避免省略自定义变量校验、HTML 转义或额外字段。输出大小仍按完整 JSON 校验。
	if draft.Format == "text" && draft.SubjectTemplate == "" && draft.TitleTemplate == "{{ .Title }}" &&
		draft.BodyTemplate == "{{ .Content }}" && len(draft.ExtraTemplateFields) == 0 && len(draft.VariableDefinitions) == 0 {
		return checkedOutput(providers.TemplateOutput{Format: "text", Title: message.Title, Body: message.Content, Extra: map[string]string{}})
	}
	item, err := e.Compile(id, version, draft)
	if err != nil {
		return providers.TemplateOutput{}, err
	}
	data, err := renderData(&message, draft.VariableDefinitions)
	if err != nil {
		return providers.TemplateOutput{}, err
	}
	output, err := item.render(data, &message)
	if len(draft.VariableDefinitions) == 0 {
		clear(data)
		renderFields.Put(data)
	}
	if err == nil && requiresJSON(draft.Format) && !json.Valid([]byte(output.Body)) {
		return output, errors.New("template: line 1 column 1: rendered body is invalid JSON")
	}
	return output, err
}

func (e *Engine) Analyze(draft Draft) ([]string, error) {
	names := map[string]bool{}
	sources := []string{draft.SubjectTemplate, draft.TitleTemplate, draft.BodyTemplate}
	for _, source := range draft.ExtraTemplateFields {
		sources = append(sources, source)
	}
	for index, source := range sources {
		if source == "" {
			continue
		}
		tmpl, err := texttemplate.New(fmt.Sprintf("analyze.%d", index)).Funcs(texttemplate.FuncMap(baseFuncs(e.currentLocation()))).Parse(source)
		if err != nil {
			return nil, sanitize(err)
		}
		for _, parsed := range tmpl.Templates() {
			collectFields(parsed.Tree.Root, names)
		}
	}
	result := make([]string, 0, len(names))
	for name := range names {
		if !builtinMessageFields[name] {
			result = append(result, name)
		}
	}
	slices.Sort(result)
	return result, nil
}

func collectFields(node parse.Node, names map[string]bool) {
	if node == nil {
		return
	}
	switch value := node.(type) {
	case *parse.ListNode:
		// 省略 else 时，接口中保存的是空的 *ListNode。
		if value == nil {
			return
		}
		for _, child := range value.Nodes {
			collectFields(child, names)
		}
	case *parse.ActionNode:
		collectFields(value.Pipe, names)
	case *parse.PipeNode:
		if value == nil { // 调用子模板时可以省略参数。
			return
		}
		for _, command := range value.Cmds {
			collectFields(command, names)
		}
	case *parse.CommandNode:
		for _, argument := range value.Args {
			collectFields(argument, names)
		}
	case *parse.FieldNode:
		if len(value.Ident) > 0 {
			names[value.Ident[0]] = true
		}
	case *parse.ChainNode:
		collectFields(value.Node, names)
	case *parse.IfNode:
		collectFields(value.Pipe, names)
		collectFields(value.List, names)
		collectFields(value.ElseList, names)
	case *parse.RangeNode:
		collectFields(value.Pipe, names)
		collectFields(value.List, names)
		collectFields(value.ElseList, names)
	case *parse.WithNode:
		collectFields(value.Pipe, names)
		collectFields(value.List, names)
		collectFields(value.ElseList, names)
	case *parse.TemplateNode:
		collectFields(value.Pipe, names)
	}
}

// 只复用内置字段数量固定的映射。单次渲染独占，执行结束后无论成功或失败
// 都清空消息引用。带自定义变量的映射独立分配，以免池中保留大容量映射。
var renderFields sync.Pool

func renderData(message *TemplateMessage, definitions []VariableDefinition) (map[string]any, error) {
	var data map[string]any
	if len(definitions) == 0 {
		data, _ = renderFields.Get().(map[string]any)
	}
	if data == nil {
		data = make(map[string]any, 12+len(definitions))
	}
	data["ID"], data["Title"], data["Content"] = message.ID, message.Title, message.Content
	data["ContentFormat"], data["Level"], data["Source"] = message.ContentFormat, message.Level, message.Source
	data["RouteKey"], data["URL"], data["Tags"] = message.RouteKey, message.URL, message.Tags
	data["Metadata"], data["CreatedAt"], data["ScheduledAt"] = message.Metadata, message.CreatedAt, message.ScheduledAt
	for _, definition := range definitions {
		value, exists := message.Metadata[definition.Name]
		if !exists && definition.HasDefault {
			value, exists = definition.Default, true
		}
		if !exists && definition.Required {
			return nil, fmt.Errorf("template variable %s is required in metadata", definition.Name)
		}
		if !exists {
			value = variableZero(definition.Type)
		}
		if !variableTypeMatches(definition.Type, value) {
			return nil, fmt.Errorf("template variable %s must be %s", definition.Name, definition.Type)
		}
		data[definition.Name] = value
	}
	return data, nil
}

func variableZero(kind string) any {
	switch kind {
	case "number":
		return float64(0)
	case "boolean":
		return false
	case "json":
		return nil
	default:
		return ""
	}
}

func variableTypeMatches(kind string, value any) bool {
	if kind == "json" {
		return true
	}
	switch kind {
	case "text":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "number":
		if value == nil {
			return false
		}
		kind := reflect.TypeOf(value).Kind()
		return kind >= reflect.Int && kind <= reflect.Float64
	default:
		return false
	}
}

func (e *Engine) RenderDigest(id string, version int, draft Draft, digest DigestContext) (providers.TemplateOutput, error) {
	item, err := e.Compile(id, version, draft)
	if err != nil {
		return providers.TemplateOutput{}, err
	}
	return item.render(digest, nil)
}

// 各字段共享同一个输出上限，循环模板在写入时即停止，避免先生成任意大的字符串。
type outputBuffer struct {
	builder   strings.Builder
	remaining int
}

var errTooLarge = fmt.Errorf("template output exceeds hard limit of %d bytes", HardOutputBytes)

func (b *outputBuffer) Write(p []byte) (int, error) {
	if len(p) > b.remaining {
		return 0, errTooLarge
	}
	b.remaining -= len(p)
	return b.builder.Write(p)
}

func (c component) execute(out *outputBuffer, data any, msg *TemplateMessage) (string, error) {
	if c.program == nil {
		return "", nil
	}
	program := c.program
	if c.contexts != nil {
		// 每个副本只由一次渲染独占。函数绑定副本中的上下文，避免为每条消息
		// 重建函数表和克隆 HTML 语法树。返回池之前清空本次消息的所有引用。
		bound, _ := c.contexts.Get().(*boundTemplate)
		if bound == nil {
			bound = new(boundTemplate)
			funcs := messageFuncs(&bound.message)
			switch t := program.(type) {
			case *htmltemplate.Template:
				clone, err := t.Clone()
				if err != nil {
					return "", err
				}
				bound.program = clone.Funcs(htmltemplate.FuncMap(funcs))
			case *texttemplate.Template:
				clone, err := t.Clone()
				if err != nil {
					return "", err
				}
				bound.program = clone.Funcs(texttemplate.FuncMap(funcs))
			}
		}
		if msg != nil {
			bound.message = *msg
		}
		defer func() {
			bound.message = TemplateMessage{}
			c.contexts.Put(bound)
		}()
		program = bound.program
	}
	out.builder.Reset()
	if err := program.Execute(out, data); err != nil {
		return "", sanitize(err)
	}
	return out.builder.String(), nil
}

func (item *compiled) render(data any, message *TemplateMessage) (providers.TemplateOutput, error) {
	out := &outputBuffer{remaining: HardOutputBytes}
	output := providers.TemplateOutput{Format: item.source.Format, Extra: map[string]string{}}
	var err error
	if output.Subject, err = item.subject.execute(out, data, message); err != nil {
		return output, err
	}
	if output.Title, err = item.title.execute(out, data, message); err != nil {
		return output, err
	}
	if output.Body, err = item.body.execute(out, data, message); err != nil {
		return output, err
	}
	for key, tmpl := range item.extra {
		value, err := tmpl.execute(out, data, message)
		if err != nil {
			return output, err
		}
		output.Extra[key] = value
	}
	return checkedOutput(output)
}

func checkedOutput(output providers.TemplateOutput) (providers.TemplateOutput, error) {
	size := len(output.Subject) + len(output.Title) + len(output.Body)
	if size > HardOutputBytes {
		return output, errTooLarge
	}
	// JSON 最坏每字节转义成六字节。只有可能越界才需要完整编码核实。
	upper := 128 + 6*(size+len(output.Format))
	for key, value := range output.Extra {
		upper += 6*(len(key)+len(value)) + 8
	}
	if upper > HardOutputBytes {
		raw, err := json.Marshal(output)
		if err != nil {
			return output, err
		}
		if len(raw) > HardOutputBytes {
			return output, errTooLarge
		}
	}
	return output, nil
}

func baseFuncs(location *time.Location) map[string]any {
	funcs := map[string]any{
		"default": func(fallback, value any) any {
			if value == nil || fmt.Sprint(value) == "" {
				return fallback
			}
			return value
		},
		"join": strings.Join, "upper": strings.ToUpper, "lower": strings.ToLower, "trim": strings.TrimSpace,
		"truncate": func(n int, value string) string {
			chars := []rune(value)
			if n < 0 {
				n = 0
			}
			if len(chars) > n {
				return string(chars[:n])
			}
			return value
		},
		"json": func(value any) (string, error) { raw, err := json.Marshal(value); return string(raw), err },
		"indent": func(n int, value string) (string, error) {
			n = max(0, n)
			if len(value) > HardOutputBytes || n > (HardOutputBytes-len(value))/(1+strings.Count(value, "\n")) {
				return "", errTooLarge
			}
			prefix := strings.Repeat(" ", n)
			return prefix + strings.ReplaceAll(value, "\n", "\n"+prefix), nil
		},
		"date":      func(layout string, value time.Time) string { return value.Format(layout) },
		"localTime": func(value time.Time) time.Time { return value.In(location) },
		"escapeHTML": func(value string) htmltemplate.HTML {
			return htmltemplate.HTML(htmltemplate.HTMLEscapeString(value))
		},
		"escapeMarkdownV2": escapeMarkdownV2,
		"escapeJSON":       func(value string) string { quoted := strconv.Quote(value); return quoted[1 : len(quoted)-1] },
	}
	maps.Copy(funcs, messageFuncs(nil))
	return funcs
}
func messageFuncs(message *TemplateMessage) map[string]any {
	return map[string]any{
		"metadata": func(path string) any {
			if message == nil {
				return nil
			}
			return metadata(message.Metadata, path)
		},
		"hasTag": func(tag string) bool {
			if message == nil {
				return false
			}
			for _, item := range message.Tags {
				if item == tag {
					return true
				}
			}
			return false
		},
	}
}

func metadata(values map[string]any, path string) any {
	var current any = values
	for range 8 {
		part, remaining, more := strings.Cut(path, ".")
		object, ok := current.(map[string]any)
		if !ok || part == "" {
			return nil
		}
		current, ok = object[part]
		if !ok {
			return nil
		}
		if !more {
			return current
		}
		path = remaining
	}
	return nil
}

var markdownReplacer = strings.NewReplacer("\\", `\\`, "_", `\_`, "*", `\*`, "[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`, "~", `\~`, "`", "\\`", ">", `\>`, "#", `\#`, "+", `\+`, "-", `\-`, "=", `\=`, "|", `\|`, "{", `\{`, "}", `\}`, ".", `\.`, "!", `\!`)

func escapeMarkdownV2(value string) string {
	return markdownReplacer.Replace(value)
}

func requiresJSON(format string) bool {
	return format == "json" || format == "card" || format == "post"
}

func sanitize(err error) error {
	message := locationPattern.ReplaceAllString(err.Error(), "template: line $1 column $2: ")
	return errors.New(message)
}
