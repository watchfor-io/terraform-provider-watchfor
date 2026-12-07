package client

import "net/http"

// notListed is the 404 for an object the API has no request of its own for
// (a variable, a report schedule) when it is not in the list that was read
// instead. Callers treat it like any 404 (IsNotFound).
func notListed(listPath, what string) *APIError {
	return &APIError{StatusCode: http.StatusNotFound, Code: CodeNotFound, Message: what + " not found", Method: http.MethodGet, Path: listPath}
}
