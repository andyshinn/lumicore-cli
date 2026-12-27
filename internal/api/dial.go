package api

import (
	"context"
	"errors"
	"net"
	"time"
)

const dialTimeout = 5 * time.Second

// dial tries IPv4 first and alone: the device has no IPv6 address, and asking for one can take
// seconds with .local names.
func dial(ctx context.Context, _, address string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp4", address)
	var noAddress *net.AddrError
	var noName *net.DNSError
	if errors.As(err, &noAddress) || (errors.As(err, &noName) && noName.IsNotFound) {
		if conn6, err6 := dialer.DialContext(ctx, "tcp6", address); err6 == nil {
			return conn6, nil
		} else if noAddress != nil {
			return nil, err6
		}
	}
	return conn, err
}
