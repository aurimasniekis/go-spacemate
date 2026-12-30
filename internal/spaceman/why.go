package spaceman

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"syscall"
)

// Why says in a few words why SpaceMan could not be reached, or "" when there
// are none. It names no address, so anybody may read it.
func Why(err error) string {
	var (
		cert    *tls.CertificateVerificationError
		name    x509.HostnameError
		invalid x509.CertificateInvalidError
		dns     *net.DNSError
		network net.Error
		proxy   *proxyError
	)
	switch {
	case errors.As(err, &proxy):
		return proxy.Error()
	case errors.As(err, &name):
		return "the certificate is for another name"
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return "the certificate has expired or is not valid yet"
	case errors.As(err, &cert):
		return "the certificate is not trusted"
	case errors.As(err, &dns) && dns.IsNotFound:
		return "the name was not found"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "timed out"
	case errors.As(err, &dns):
		return "the name could not be looked up"
	}
	return ""
}
