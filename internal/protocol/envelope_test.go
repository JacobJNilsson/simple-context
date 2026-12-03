package protocol

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestCheckRequest checks the envelope rules and the params rules: version 1, a known op, an id of 1 to 64 bytes,
// at most 8 trace entries, a query of at most 1 KiB, a limit of 0 to 100, and valid paths.
func TestCheckRequest(t *testing.T) {
	tests := []struct {
		name     string
		req      Request
		wantKind Kind
	}{
		{name: "valid search", req: Request{Version: "1", ID: "7", Op: "search"}},
		{name: "valid call with a trace of 8", req: Request{Version: "1", ID: "7", Op: "call", Trace: make([]string, 8)}},
		{name: "id of 64 bytes", req: Request{Version: "1", ID: strings.Repeat("a", 64), Op: "describe"}},
		{name: "version 2", req: Request{Version: "2", ID: "7", Op: "search"}, wantKind: KindUnsupportedVersion},
		{name: "missing version", req: Request{ID: "7", Op: "search"}, wantKind: KindUnsupportedVersion},
		{name: "unknown op", req: Request{Version: "1", ID: "7", Op: "zz"}, wantKind: KindBadRequest},
		{name: "missing id", req: Request{Version: "1", Op: "search"}, wantKind: KindBadRequest},
		{name: "id of 65 bytes", req: Request{Version: "1", ID: strings.Repeat("a", 65), Op: "search"}, wantKind: KindBadRequest},
		{name: "trace of 9", req: Request{Version: "1", ID: "7", Op: "search", Trace: make([]string, 9)}, wantKind: KindTooDeep},
		{name: "query of 1 KiB", req: search(`{"query":"` + strings.Repeat("a", 1024) + `"}`)},
		{name: "query of 1 KiB + 1", req: search(`{"query":"` + strings.Repeat("a", 1025) + `"}`), wantKind: KindBadRequest},
		{name: "limit 0 means the default", req: search(`{"limit":0}`)},
		{name: "limit 100", req: search(`{"limit":100}`)},
		{name: "limit 101", req: search(`{"limit":101}`), wantKind: KindBadRequest},
		{name: "limit -1", req: search(`{"limit":-1}`), wantKind: KindBadRequest},
		{name: "search in a branch", req: search(`{"in":"team/papers"}`)},
		{name: "search in a bad path", req: search(`{"in":"Team"}`), wantKind: KindBadRequest},
		{name: "search params not an object", req: search(`[1]`), wantKind: KindBadRequest},
		{name: "describe the root", req: Request{Version: "1", ID: "7", Op: "describe", Params: json.RawMessage(`{"path":""}`)}},
		{name: "describe a bad path", req: Request{Version: "1", ID: "7", Op: "describe", Params: json.RawMessage(`{"path":"a//b"}`)}, wantKind: KindBadRequest},
		{name: "call a tool", req: Request{Version: "1", ID: "7", Op: "call", Params: json.RawMessage(`{"path":"team/foods/product","args":{"barcode":"1"}}`)}},
		{name: "call a path of 9 segments", req: Request{Version: "1", ID: "7", Op: "call", Params: json.RawMessage(`{"path":"a/b/c/d/e/f/g/h/i"}`)}, wantKind: KindTooDeep},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckRequest(tt.req)

			if tt.wantKind == "" {
				if err != nil {
					t.Fatalf("CheckRequest() = %v, want nil", err)
				}
				return
			}
			if err == nil || err.Kind != tt.wantKind {
				t.Fatalf("CheckRequest() = %v, want kind %s", err, tt.wantKind)
			}
		})
	}
}

// search returns a valid search request with params as its JSON params.
func search(params string) Request {
	return Request{Version: "1", ID: "7", Op: "search", Params: json.RawMessage(params)}
}

func TestCheckRequestUnsupportedVersionListsSupportedMajors(t *testing.T) {
	err := CheckRequest(Request{Version: "2", ID: "7", Op: "search"})

	if err == nil || !slices.Equal(err.Supported, []string{"1"}) {
		t.Fatalf("CheckRequest() = %+v, want supported [1]", err)
	}
}

func TestDecodeIgnoresUnknownFields(t *testing.T) {
	line := `{"sctx":"1","id":"7","ok":true,"future":1,"result":{"name":"lib","extra":{"a":2}}}`
	var reply Reply
	if err := json.Unmarshal([]byte(line), &reply); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	var result struct{ Name string }

	err := reply.Decode(&result)

	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if result.Name != "lib" {
		t.Errorf("Decode() name = %q, want %q", result.Name, "lib")
	}
}

func TestDecodeReturnsTheReplyError(t *testing.T) {
	line := `{"sctx":"1","id":"7","ok":false,"error":{"kind":"not_found","message":"no tool","path":"team/food","hint":"x"}}`
	var reply Reply
	if err := json.Unmarshal([]byte(line), &reply); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}

	err := reply.Decode(&struct{}{})

	var replyErr *Error
	if !errors.As(err, &replyErr) {
		t.Fatalf("Decode() error = %v, want an *Error", err)
	}
	want := Error{Kind: KindNotFound, Message: "no tool", Path: "team/food"}
	if replyErr.Kind != want.Kind || replyErr.Message != want.Message || replyErr.Path != want.Path {
		t.Errorf("Decode() error = %+v, want %+v", *replyErr, want)
	}
}

func TestSuccessAndFailureEchoTheRequestID(t *testing.T) {
	req := Request{Version: "1", ID: "7", Op: "describe"}

	ok := Success(req, map[string]string{"name": "lib"})
	failed := Failure(req, &Error{Kind: KindNotFound, Message: "no tool"})

	if ok.Version != "1" || ok.ID != "7" || !ok.OK || string(ok.Result) != `{"name":"lib"}` {
		t.Errorf("Success() = %+v, want version 1, id 7, ok and the result", ok)
	}
	if failed.Version != "1" || failed.ID != "7" || failed.OK || failed.Error.Kind != KindNotFound {
		t.Errorf("Failure() = %+v, want version 1, id 7, not ok and kind not_found", failed)
	}
}

func TestSuccessWithAnUnmarshalableResultGivesInternal(t *testing.T) {
	reply := Success(Request{Version: "1", ID: "7"}, func() {})

	if reply.OK || reply.Error == nil || reply.Error.Kind != KindInternal {
		t.Errorf("Success() = %+v, want kind internal", reply)
	}
}

func TestNewRequestFillsVersionAndAFreshID(t *testing.T) {
	first, err := NewRequest("describe", map[string]string{"path": ""})
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	second, err := NewRequest("describe", nil)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}

	if CheckRequest(first) != nil || CheckRequest(second) != nil {
		t.Errorf("CheckRequest() of new requests = %v, %v, want nil", CheckRequest(first), CheckRequest(second))
	}
	if first.ID == second.ID {
		t.Errorf("NewRequest() ids are both %q, want two ids", first.ID)
	}
	if string(first.Params) != `{"path":""}` {
		t.Errorf("NewRequest() params = %s, want {\"path\":\"\"}", first.Params)
	}
}
