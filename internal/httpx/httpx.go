// Package httpx contains the transport conventions shared by every handler:
// the JSON envelope, typed API errors, request decoding and pagination.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Envelope is the single response shape for the whole API.
type Envelope struct {
	Success bool       `json:"success"`
	Data    any        `json:"data,omitempty"`
	Error   *ErrorBody `json:"error,omitempty"`
	Meta    *Meta      `json:"meta,omitempty"`
}

type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

type Meta struct {
	RequestID string `json:"requestId,omitempty"`
	Page      *Page  `json:"page,omitempty"`
}

type Page struct {
	Limit   int   `json:"limit"`
	Offset  int   `json:"offset"`
	Total   int64 `json:"total"`
	HasMore bool  `json:"hasMore"`
}

// APIError is a domain error that carries the HTTP status and stable machine
// code. Handlers return it directly; the wrapper serialises it.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

func NewError(status int, code, message string) *APIError {
	return &APIError{Status: status, Code: code, Message: message}
}

func (e *APIError) WithDetails(d any) *APIError {
	e.Details = d
	return e
}

func BadRequest(code, message string) *APIError {
	return NewError(http.StatusBadRequest, code, message)
}
func Unauthorized(code, message string) *APIError {
	return NewError(http.StatusUnauthorized, code, message)
}
func Forbidden(code, message string) *APIError { return NewError(http.StatusForbidden, code, message) }
func NotFound(code, message string) *APIError  { return NewError(http.StatusNotFound, code, message) }
func Conflict(code, message string) *APIError  { return NewError(http.StatusConflict, code, message) }
func Unprocessable(code, message string) *APIError {
	return NewError(http.StatusUnprocessableEntity, code, message)
}
func TooMany(code, message string) *APIError {
	return NewError(http.StatusTooManyRequests, code, message)
}
func Internal(message string) *APIError {
	return NewError(http.StatusInternalServerError, "internal_error", message)
}

// StatusError maps any error onto an APIError, defaulting to a 500 without
// leaking internal detail to the client.
func StatusError(err error) *APIError {
	var api *APIError
	if errors.As(err, &api) {
		return api
	}
	return Internal("Something went wrong. Please try again.")
}

func writeJSON(w http.ResponseWriter, status int, env Envelope) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(env)
}

// JSON writes a successful envelope.
func JSON(w http.ResponseWriter, r *http.Request, status int, data any) {
	writeJSON(w, status, Envelope{Success: true, Data: data, Meta: metaFor(r)})
}

func OK(w http.ResponseWriter, r *http.Request, data any) {
	JSON(w, r, http.StatusOK, data)
}

func Created(w http.ResponseWriter, r *http.Request, data any) {
	JSON(w, r, http.StatusCreated, data)
}

// Paginated writes a list response with page metadata.
func Paginated(w http.ResponseWriter, r *http.Request, data any, limit, offset int, total int64) {
	env := Envelope{Success: true, Data: data, Meta: metaFor(r)}
	env.Meta.Page = &Page{Limit: limit, Offset: offset, Total: total, HasMore: int64(offset+limit) < total}
	writeJSON(w, http.StatusOK, env)
}

// Fail serialises an error. Unknown errors become 500s and are expected to be
// logged by the middleware before reaching here.
func Fail(w http.ResponseWriter, r *http.Request, err error) {
	api := StatusError(err)
	env := Envelope{Success: false, Error: &ErrorBody{Code: api.Code, Message: api.Message, Details: api.Details}, Meta: metaFor(r)}
	writeJSON(w, api.Status, env)
}

// NoContent writes a 204 with no body.
func NoContent(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) }

type ctxKey int

const (
	requestIDKey ctxKey = iota
	userIDKey
	userRoleKey
)

func WithRequestID(r *http.Request, id string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), requestIDKey, id))
}

func RequestID(r *http.Request) string {
	if v, ok := r.Context().Value(requestIDKey).(string); ok {
		return v
	}
	return ""
}

// WithIdentity attaches the authenticated principal to the request context.
func WithIdentity(r *http.Request, userID, role string) *http.Request {
	ctx := context.WithValue(r.Context(), userIDKey, userID)
	ctx = context.WithValue(ctx, userRoleKey, role)
	return r.WithContext(ctx)
}

// Identity returns the authenticated user id and role.
func Identity(r *http.Request) (userID, role string) {
	userID, _ = r.Context().Value(userIDKey).(string)
	role, _ = r.Context().Value(userRoleKey).(string)
	return
}

func metaFor(r *http.Request) *Meta {
	id := RequestID(r)
	if id == "" {
		return nil
	}
	return &Meta{RequestID: id}
}

// DecodeJSON reads a single JSON object into dst with a hard body limit.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) *APIError {
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	ct := r.Header.Get("Content-Type")
	if ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return NewError(http.StatusUnsupportedMediaType, "unsupported_media_type", "Request body must be application/json.")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var syntax *json.SyntaxError
		var typeErr *json.UnmarshalTypeError
		switch {
		case errors.As(err, &syntax):
			return BadRequest("invalid_json", fmt.Sprintf("Malformed JSON near byte %d.", syntax.Offset))
		case errors.As(err, &typeErr):
			return BadRequest("invalid_field_type", fmt.Sprintf("Field %q has the wrong type.", typeErr.Field))
		case errors.Is(err, io.EOF):
			return BadRequest("empty_body", "A JSON body is required.")
		case strings.Contains(err.Error(), "unknown field"):
			return BadRequest("unknown_field", err.Error())
		case strings.Contains(err.Error(), "request body too large"):
			return NewError(http.StatusRequestEntityTooLarge, "body_too_large", "Request body is too large.")
		default:
			return BadRequest("invalid_json", "The request body could not be parsed.")
		}
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return BadRequest("multiple_json_values", "Request body must contain exactly one JSON object.")
	}
	return nil
}

// Pagination reads limit/offset query parameters and clamps them.
func Pagination(r *http.Request, defLimit, maxLimit int) (limit, offset int, err *APIError) {
	limit, offset = defLimit, 0
	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 {
			return 0, 0, BadRequest("invalid_limit", "limit must be a positive integer.")
		}
		limit = n
	}
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 0 {
			return 0, 0, BadRequest("invalid_offset", "offset must be a non-negative integer.")
		}
		offset = n
	}
	if maxLimit > 0 && limit > maxLimit {
		limit = maxLimit
	}
	return limit, offset, nil
}

// QueryInt parses an optional integer query parameter.
func QueryInt(r *http.Request, name string, def int) (int, *APIError) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, BadRequest("invalid_"+name, fmt.Sprintf("%s must be an integer.", name))
	}
	return n, nil
}

// Bearer extracts a bearer token from the Authorization header.
func Bearer(r *http.Request) (string, bool) {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", false
	}
	tok := strings.TrimSpace(h[len(prefix):])
	return tok, tok != ""
}
