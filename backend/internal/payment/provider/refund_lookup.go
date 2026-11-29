package provider

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
)

func isRefundTransportUnavailable(err error) bool {
	var transportErr net.Error
	return errors.As(err, &transportErr) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func isRefundLookupRetryStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}
