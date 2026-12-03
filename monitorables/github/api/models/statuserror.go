package models

import (
	"errors"
	"fmt"
	"net/http"
)

// StatusError is returned when GitHub answers a request with an unexpected status code
type StatusError struct {
	StatusCode int
	Body       string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("github returned status %d: %s", e.StatusCode, e.Body)
}

// IsNotFound tells whether err is a 404 answer of GitHub
func IsNotFound(err error) bool {
	var statusError *StatusError
	return errors.As(err, &statusError) && statusError.StatusCode == http.StatusNotFound
}
