package server

import (
	"crypto/tls"
	"fmt"
	"net"
)

/*
@Listen opens a plain TCP listener on a loopback address.
*/
func Listen(addr string) (net.Listener, error) {
	return Config{}.Listen(addr)
}

/*
@Listen opens a listener, with TLS if c has it. An address that other machines
can reach needs a password, and TLS too unless AllowPlaintext is set.
*/
func (c Config) Listen(addr string) (net.Listener, error) {
	tcpAddr, err := net.ResolveTCPAddr("tcp", addr)

	if err != nil {
		return nil, err
	}

	if !tcpAddr.IP.IsLoopback() {
		if c.Password == "" {
			return nil, fmt.Errorf("refusing to listen on %q: without a password only loopback addresses are allowed", addr)
		}

		if c.TLS == nil {
			if !c.AllowPlaintext {
				return nil, fmt.Errorf("refusing to listen on %q without TLS: the password and the data would be readable on the network", addr)
			}

			c.withDefaults().Logger.Warn("no TLS: the password and the data are readable on the network", "addr", addr)
		}
	}

	ln, err := net.ListenTCP("tcp", tcpAddr)

	if err != nil {
		return nil, err
	}

	if c.TLS != nil {
		return tls.NewListener(ln, c.TLS), nil
	}

	return ln, nil
}
