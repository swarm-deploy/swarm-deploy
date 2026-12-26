package httpresponse

// StatusError wraps an error with an explicit HTTP status.
type StatusError struct {
	code int
	err  error
}

func (e *StatusError) Error() string {
	return e.err.Error()
}

func (e *StatusError) Unwrap() error {
	return e.err
}

// WithStatus wraps err with the HTTP status used in the response.
func WithStatus(code int, err error) error {
	return &StatusError{
		code: code,
		err:  err,
	}
}

// StatusCode returns the HTTP status used in the response.
func (e *StatusError) StatusCode() int {
	return e.code
}
