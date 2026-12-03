package router

import (
	"encoding/json"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/secret"
)

// redact returns reply with <redacted> in place of each value of Options.Secrets, in its result and in its error's message and path.
func (r *Router) redact(req protocol.Request, reply protocol.Reply) protocol.Reply {
	if len(r.opts.Secrets) == 0 {
		return reply
	}
	if len(reply.Result) > 0 {
		reply.Result = secret.Redact(reply.Result, r.opts.Secrets)
		// A secret value that matches a JSON number or a literal such as true leaves invalid JSON after the redaction.
		if !json.Valid(reply.Result) {
			return protocol.Failure(req, &protocol.Error{Kind: protocol.KindInternal, Message: "the reply held a secret value outside a JSON string"})
		}
	}
	if reply.Error != nil {
		redacted := *reply.Error
		redacted.Message = string(secret.Redact([]byte(redacted.Message), r.opts.Secrets))
		redacted.Path = string(secret.Redact([]byte(redacted.Path), r.opts.Secrets))
		reply.Error = &redacted
	}
	return reply
}
