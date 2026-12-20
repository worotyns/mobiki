package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/worotyns/mobiki/internal/auth"
)

const defaultProtocolVersion = "2025-03-26"

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeRPCError(w http.ResponseWriter, status int, id any, code int, message string) {
	writeJSON(w, status, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
}

func writeRPCResult(w http.ResponseWriter, id any, result any) {
	writeJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func (s *Service) writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeRPCError(w, http.StatusUnauthorized, nil, -32001, "Unauthorized")
}

// ServeHTTP implements the Streamable HTTP MCP endpoint. It is stateless:
// every request is authenticated independently with a bearer token, so no
// MCP session cookie or CSRF token is involved.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{
			"error": "Method not allowed",
			"code":  "method_not_allowed",
		})
		return
	}

	token, ok := auth.ParseBearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.writeUnauthorized(w)
		return
	}
	identity, err := s.auth.AuthenticateMCPToken(token)
	if err != nil {
		s.writeUnauthorized(w)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeRPCError(w, http.StatusRequestEntityTooLarge, nil, -32600, "Request too large")
			return
		}
		writeRPCError(w, http.StatusBadRequest, nil, -32700, "Parse error")
		return
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		writeRPCError(w, http.StatusBadRequest, nil, -32700, "Parse error")
		return
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		writeRPCError(w, http.StatusBadRequest, nil, -32700, "Parse error")
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		writeRPCError(w, http.StatusBadRequest, nil, -32700, "Parse error")
		return
	}
	obj, ok := parsed.(map[string]any)
	if !ok {
		writeRPCError(w, http.StatusOK, nil, -32600, "Invalid Request")
		return
	}

	id, hasID := obj["id"]
	idPresent := hasID && id != nil
	errID := any(nil)
	if idPresent {
		errID = id
	}
	if version, ok := obj["jsonrpc"].(string); !ok || version != "2.0" {
		writeRPCError(w, http.StatusOK, errID, -32600, "Invalid Request")
		return
	}
	method, ok := obj["method"].(string)
	if !ok || strings.TrimSpace(method) == "" {
		writeRPCError(w, http.StatusOK, errID, -32600, "Invalid Request")
		return
	}

	// JSON-RPC notifications (including notifications/initialized) have no id
	// and receive an empty 202 response.
	if !idPresent {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	switch method {
	case "notifications/initialized":
		writeRPCResult(w, id, map[string]any{})
	case "initialize":
		protocolVersion := defaultProtocolVersion
		if params, ok := obj["params"].(map[string]any); ok {
			if requested, ok := params["protocolVersion"].(string); ok && strings.TrimSpace(requested) != "" && len(requested) <= 64 {
				protocolVersion = strings.TrimSpace(requested)
			}
		}
		writeRPCResult(w, id, map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "mobiki",
				"version": "1.0.0",
			},
			"instructions": Instructions,
		})
	case "ping":
		writeRPCResult(w, id, map[string]any{})
	case "tools/list":
		writeRPCResult(w, id, map[string]any{
			"tools": allowedTools(identity),
		})
	case "tools/call":
		result, rpcErr := s.handleToolsCall(identity, obj["params"])
		if rpcErr != nil {
			writeRPCError(w, http.StatusOK, id, rpcErr.Code, rpcErr.Message)
			return
		}
		writeRPCResult(w, id, result)
	default:
		writeRPCError(w, http.StatusOK, id, -32601, "Method not found")
	}
}

func (s *Service) handleToolsCall(identity *auth.MCPTokenIdentity, rawParams any) (any, *rpcError) {
	params, ok := rawParams.(map[string]any)
	if !ok {
		return nil, &rpcError{Code: -32602, Message: "Invalid params: expected an object"}
	}
	name, _ := params["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, &rpcError{Code: -32602, Message: "Invalid params: tool name is required"}
	}
	rawArgs := params["arguments"]
	args := map[string]any{}
	if rawArgs != nil {
		m, ok := rawArgs.(map[string]any)
		if !ok {
			return nil, &rpcError{Code: -32602, Message: "Invalid params: arguments must be an object"}
		}
		args = m
	}
	scope, known := toolRequiredScope(name)
	if !known {
		return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("Unknown tool: %s", name)}
	}
	if !identity.HasScope(scope) {
		return permissionDenied(name, scope), nil
	}

	switch name {
	case "get_page":
		var a getPageArgs
		if err := decodeToolArguments(args, &a); err != nil {
			return errorResult("Invalid arguments: " + err.Error()), nil
		}
		return s.toolGetPage(identity.AuthorID, a), nil
	case "search_page":
		var a searchPageArgs
		if err := decodeToolArguments(args, &a); err != nil {
			return errorResult("Invalid arguments: " + err.Error()), nil
		}
		return s.toolSearchPage(a), nil
	case "index":
		var a indexPathArgs
		if err := decodeToolArguments(args, &a); err != nil {
			return errorResult("Invalid arguments: " + err.Error()), nil
		}
		return s.toolIndex(a), nil
	case "create_page":
		var a createPageArgs
		if err := decodeToolArguments(args, &a); err != nil {
			return errorResult("Invalid arguments: " + err.Error()), nil
		}
		return s.toolCreatePage(identity.AuthorID, a), nil
	case "edit_page":
		var a editPageArgs
		if err := decodeToolArguments(args, &a); err != nil {
			return errorResult("Invalid arguments: " + err.Error()), nil
		}
		return s.toolEditPage(identity.AuthorID, a), nil
	default:
		return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("Unknown tool: %s", name)}
	}
}

func decodeToolArguments(args map[string]any, dst any) error {
	b, err := json.Marshal(args)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func permissionDenied(tool, scope string) toolResult {
	return errorResult(fmt.Sprintf("Permission denied: this token lacks the %q scope required for %s", scope, tool))
}
