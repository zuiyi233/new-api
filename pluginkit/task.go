package pluginkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"

	"github.com/MoeForge/moego/base64"
	"github.com/MoeForge/moego/regexp"
)

// MaxTaskArtifacts is the most artifacts listArtifacts may return.
const MaxTaskArtifacts = 64

var taskArtifactKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$`)

// ErrSubmitClientResponse is the error of a parseSubmitResponse result that
// carries the removed clientResponse member.
var ErrSubmitClientResponse = errors.New("parseSubmitResponse must not return clientResponse")

// RequestDescriptor is the request a request-building hook returns
// (buildSubmitRequest, buildQueryRequest, buildBatchQueryRequest).
type RequestDescriptor struct {
	ResponseType   string            `json:"responseType"`
	URL            string            `json:"url"`
	Method         string            `json:"method"`
	Headers        map[string]string `json:"headers"`
	Body           any               `json:"body"`
	Credentialless bool              `json:"credentialless"`
	Action         string            `json:"action"`
	Model          string            `json:"model"`
	RewriteModel   string            `json:"rewriteModel"`
	BodyType       string            `json:"bodyType"`
	Parts          []RequestPart     `json:"parts"`
	// BodyText is the body as JSON.stringify wrote it, for a plugin that
	// preserves JSON order: the upstream gets the members in that order.
	BodyText json.RawMessage `json:"-"`
	// ContentPath and MimeType are read from buildContentRequest only: the
	// artifact's bytes are a base64 string at that path of the JSON reply.
	ContentPath []any  `json:"contentPath"`
	MimeType    string `json:"mimeType"`
}

// RequestPart is one part of a multipart request descriptor.
type RequestPart struct {
	Name     string `json:"name"`
	Value    any    `json:"value"`
	FileRef  string `json:"fileRef"`
	Filename string `json:"filename"`
}

// orderedRequestDescriptor is RequestDescriptor as a plugin that preserves
// JSON order returns it: decoded from the JSON.stringify text of the result,
// with the body kept as that text.
type orderedRequestDescriptor struct {
	ResponseType   string            `json:"responseType"`
	URL            string            `json:"url"`
	Method         string            `json:"method"`
	Headers        map[string]string `json:"headers"`
	Body           json.RawMessage   `json:"body"`
	Credentialless bool              `json:"credentialless"`
	Action         string            `json:"action"`
	Model          string            `json:"model"`
	RewriteModel   string            `json:"rewriteModel"`
	BodyType       string            `json:"bodyType"`
	Parts          []RequestPart     `json:"parts"`
	ContentPath    []any             `json:"contentPath"`
	MimeType       string            `json:"mimeType"`
}

// CallRequestDescriptor runs a request-building hook. A plugin that preserves
// JSON order has its descriptor decoded from the JSON.stringify text of the
// result, with the body kept as that text (BodyText) for the upstream.
func (p *LoadedPlugin) CallRequestDescriptor(ctx context.Context, hook string, args ...any) (RequestDescriptor, error) {
	if !p.Meta.PreservesJSONOrder() {
		var descriptor RequestDescriptor
		err := p.Engine.CallInto(ctx, &descriptor, hook, args...)
		return descriptor, err
	}
	var ordered orderedRequestDescriptor
	if err := p.Engine.CallJSONInto(ctx, &ordered, hook, args...); err != nil {
		return RequestDescriptor{}, err
	}
	descriptor := RequestDescriptor{
		ResponseType: ordered.ResponseType, URL: ordered.URL, Method: ordered.Method, Headers: ordered.Headers,
		Credentialless: ordered.Credentialless, Action: ordered.Action, Model: ordered.Model,
		RewriteModel: ordered.RewriteModel, BodyType: ordered.BodyType, Parts: ordered.Parts,
		ContentPath: ordered.ContentPath, MimeType: ordered.MimeType,
	}
	switch {
	case len(ordered.Body) == 0 || string(ordered.Body) == "null":
	case ordered.Body[0] == '"':
		// A string body is the plugin's own text, sent as it is.
		var text string
		if err := unmarshalJSON(ordered.Body, &text); err != nil {
			return RequestDescriptor{}, err
		}
		descriptor.Body = text
	default:
		descriptor.Body, descriptor.BodyText = ordered.Body, ordered.Body
	}
	return descriptor, nil
}

// TaskResult is a terminal or in-progress task a parse hook reports.
type TaskResult struct {
	Code             int     `json:"code"`
	TaskID           string  `json:"taskId"`
	Status           string  `json:"status"`
	Progress         string  `json:"progress"`
	Reason           string  `json:"reason"`
	URL              string  `json:"url"`
	RemoteURL        string  `json:"remoteUrl"`
	CompletionTokens float64 `json:"completionTokens"`
	TotalTokens      float64 `json:"totalTokens"`
	State            any     `json:"state"`
}

// SubmitResponse is what a parseSubmitResponse hook receives: the upstream
// reply as the host read it.
type SubmitResponse struct {
	StatusCode int                 `json:"statusCode"`
	Headers    map[string][]string `json:"headers"`
	Body       any                 `json:"body"`
}

// ParsedSubmitResponse is the decoded result of parseSubmitResponse. State is
// the plugin state the hook returned, kept as JSON text; nil when it returned
// none.
type ParsedSubmitResponse struct {
	TaskID    string
	TaskData  any
	Immediate *TaskResult
	State     []byte
}

// CallParseSubmitResponse runs parseSubmitResponse, rejects the removed
// clientResponse member, and requires a task id. A result the host cannot
// decode is a *ResultError; a hook failure is whatever the engine returned.
func (p *LoadedPlugin) CallParseSubmitResponse(ctx context.Context, driver map[string]any, response SubmitResponse) (ParsedSubmitResponse, error) {
	value, err := p.Engine.Call(ctx, "parseSubmitResponse", driver, response)
	if err != nil {
		return ParsedSubmitResponse{}, err
	}
	if object, ok := value.(map[string]any); ok {
		if _, forbidden := object["clientResponse"]; forbidden {
			return ParsedSubmitResponse{}, ErrSubmitClientResponse
		}
	}
	var parsed struct {
		TaskID    string      `json:"taskId"`
		TaskData  any         `json:"taskData"`
		Immediate *TaskResult `json:"immediate"`
		State     any         `json:"state"`
	}
	if err := ConvertJSON(value, &parsed); err != nil {
		return ParsedSubmitResponse{}, &ResultError{err: err}
	}
	if strings.TrimSpace(parsed.TaskID) == "" {
		return ParsedSubmitResponse{}, &ResultError{err: fmt.Errorf("plugin returned an empty taskId")}
	}
	result := ParsedSubmitResponse{TaskID: parsed.TaskID, TaskData: parsed.TaskData, Immediate: parsed.Immediate}
	if parsed.State != nil {
		if result.State, err = marshalJSON(parsed.State); err != nil {
			return ParsedSubmitResponse{}, err
		}
	}
	return result, nil
}

// Artifact is one task output listArtifacts declares.
type Artifact struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	MimeType string `json:"mimeType,omitempty"`
}

// ValidArtifactKey reports whether key is a well-formed artifact key.
func ValidArtifactKey(key string) bool {
	return taskArtifactKeyPattern.MatchString(key)
}

// ValidateArtifacts checks a listArtifacts result and returns it.
func ValidateArtifacts(value any) ([]Artifact, error) {
	encoded, err := marshalJSON(value)
	if err != nil {
		return nil, fmt.Errorf("plugin returned invalid artifacts")
	}
	var items []map[string]any
	if err = unmarshalJSON(encoded, &items); err != nil {
		return nil, fmt.Errorf("plugin listArtifacts must return an array")
	}
	if len(items) > MaxTaskArtifacts {
		return nil, fmt.Errorf("plugin returned too many artifacts")
	}
	artifacts := make([]Artifact, 0, len(items))
	keys := make(map[string]struct{}, len(items))
	for _, item := range items {
		for field := range item {
			if field != "key" && field != "type" && field != "mimeType" {
				return nil, fmt.Errorf("plugin artifact contains unsupported field %q", field)
			}
		}
		key, keyOK := item["key"].(string)
		artifactType, typeOK := item["type"].(string)
		if !keyOK || !taskArtifactKeyPattern.MatchString(key) {
			return nil, fmt.Errorf("plugin artifact has invalid key")
		}
		if _, exists := keys[key]; exists {
			return nil, fmt.Errorf("plugin artifact keys must be unique")
		}
		keys[key] = struct{}{}
		switch artifactType {
		case "video", "audio", "image", "file":
		default:
			if !typeOK {
				return nil, fmt.Errorf("plugin artifact has invalid type")
			}
			return nil, fmt.Errorf("plugin artifact has unsupported type")
		}
		mimeType := ""
		if rawMimeType, exists := item["mimeType"]; exists {
			var mimeTypeOK bool
			mimeType, mimeTypeOK = rawMimeType.(string)
			if !mimeTypeOK || len(mimeType) > 255 || strings.ContainsAny(mimeType, "\r\n") {
				return nil, fmt.Errorf("plugin artifact has invalid mimeType")
			}
		}
		artifacts = append(artifacts, Artifact{Key: key, Type: artifactType, MimeType: mimeType})
	}
	return artifacts, nil
}

// HookHTTPResponse is the response summary a parse hook receives for an
// upstream reply it did not decode itself.
func HookHTTPResponse(resp *http.Response) map[string]any {
	headers := map[string]string{}
	status := 0
	if resp != nil {
		status = resp.StatusCode
		for name, values := range resp.Header {
			if len(values) > 0 {
				headers[name] = values[0]
			}
		}
	}
	return map[string]any{"status": status, "headers": headers}
}

// gatewayCredentialHeaders carry the client's gateway credentials. Driver
// hooks receive every other request header.
var gatewayCredentialHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie", "X-Api-Key", "X-Goog-Api-Key", "Mj-Api-Secret"}

// ClientRequestHeaders is the client's request headers as decoders and driver
// hooks receive them: the first value of each under its canonical name,
// without the headers that carry gateway credentials, and with Content-Type
// and Accept always present.
func ClientRequestHeaders(header http.Header) map[string]string {
	headers := make(map[string]string, len(header)+2)
	for name, values := range header {
		name = http.CanonicalHeaderKey(name)
		if len(values) > 0 && !slices.Contains(gatewayCredentialHeaders, name) {
			headers[name] = values[0]
		}
	}
	headers["Content-Type"] = header.Get("Content-Type")
	headers["Accept"] = header.Get("Accept")
	return headers
}

// EncodeFilePlaceholders replaces every file placeholder in a hook body with
// its bytes: base64 or a data URL, bounded per file by limit and in total by
// limit.
func EncodeFilePlaceholders(body any, form *multipart.Form, limit int64) (any, error) {
	var total int64
	return encodeFilePlaceholders(body, form, limit, &total)
}

func encodeFilePlaceholders(value any, form *multipart.Form, limit int64, total *int64) (any, error) {
	switch typed := value.(type) {
	case map[string]any:
		if _, isPlaceholder := typed["__fileRef"]; isPlaceholder {
			return encodeFilePlaceholder(typed, form, limit, total)
		}
		for key, item := range typed {
			replaced, err := encodeFilePlaceholders(item, form, limit, total)
			if err != nil {
				return nil, err
			}
			typed[key] = replaced
		}
		return typed, nil
	case []any:
		for index, item := range typed {
			replaced, err := encodeFilePlaceholders(item, form, limit, total)
			if err != nil {
				return nil, err
			}
			typed[index] = replaced
		}
		return typed, nil
	default:
		return value, nil
	}
}

func encodeFilePlaceholder(placeholder map[string]any, form *multipart.Form, limit int64, total *int64) (string, error) {
	for key := range placeholder {
		switch key {
		case "__fileRef", "encoding", "mimeType", "maxBytes":
		default:
			return "", fmt.Errorf("invalid file placeholder")
		}
	}
	ref, _ := placeholder["__fileRef"].(string)
	if strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("unknown file reference %q", ref)
	}
	encoding, _ := placeholder["encoding"].(string)
	if encoding != "base64" && encoding != "dataUrl" {
		return "", fmt.Errorf("file placeholder encoding must be \"base64\" or \"dataUrl\"")
	}
	if form == nil {
		return "", fmt.Errorf("unknown file reference %q", ref)
	}
	field, index, validRef := ParseFileReference(ref)
	files := form.File[field]
	if !validRef || index >= len(files) {
		return "", fmt.Errorf("unknown file reference %q", ref)
	}
	header := files[index]
	maxBytes := limit
	if raw, exists := placeholder["maxBytes"]; exists {
		n, ok := placeholderNumber(raw)
		if !ok || n <= 0 || n != math.Trunc(n) {
			return "", fmt.Errorf("invalid file placeholder")
		}
		if int64(n) < maxBytes {
			maxBytes = int64(n)
		}
	}
	if header.Size > maxBytes {
		return "", fmt.Errorf("file %q exceeds the %d byte limit", ref, maxBytes)
	}
	file, openErr := header.Open()
	if openErr != nil {
		return "", openErr
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxBytes+1))
	file.Close()
	if readErr != nil {
		return "", readErr
	}
	if int64(len(data)) > maxBytes {
		return "", fmt.Errorf("file %q exceeds the %d byte limit", ref, maxBytes)
	}
	if *total+int64(len(data)) > limit {
		return "", fmt.Errorf("inlined files exceed the %d byte limit", limit)
	}
	*total += int64(len(data))
	if encoding == "base64" {
		return base64.StdEncoding.EncodeToString(data), nil
	}
	mimeType := "application/octet-stream"
	if override, ok := placeholder["mimeType"].(string); ok && strings.TrimSpace(override) != "" {
		mimeType = override
	} else if contentType := header.Header.Get("Content-Type"); contentType != "" {
		mimeType = contentType
	}
	return base64.EncodeDataURL(mimeType, data), nil
}

func placeholderNumber(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case int64:
		return float64(number), true
	case int:
		return float64(number), true
	default:
		return 0, false
	}
}

// ReturnedState is the state member of a hook result as JSON text, false when
// the result carries none.
func ReturnedState(value any) ([]byte, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	state, exists := object["state"]
	if !exists || state == nil {
		return nil, false
	}
	data, err := marshalJSON(state)
	if err != nil {
		return nil, false
	}
	return data, true
}

// ConvertJSON rewrites a hook result into target through the module's JSON
// codec, so number forms and member handling match every other plugin value.
func ConvertJSON(value any, target any) error {
	data, err := marshalJSON(value)
	if err != nil {
		return err
	}
	return unmarshalJSON(data, target)
}
