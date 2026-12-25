package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/sparewheel/glovebox/protocol"
)

const passwordEnv = "GLOVEBOX_PASSWORD"

/*
@loadPassword reads the password from file, or from the environment if file is
empty. There is no flag for the password itself: other users would see it in
the list of processes. A password that is set but empty is an error, since the
server would otherwise run without one unnoticed.
*/
func loadPassword(file string) (string, error) {
	var password, source string

	if file != "" {
		data, err := os.ReadFile(file)

		if err != nil {
			return "", err
		}

		password, source = strings.TrimRight(string(data), "\r\n"), file
	} else {
		value, ok := os.LookupEnv(passwordEnv)

		if !ok {
			return "", nil
		}

		password, source = value, "$"+passwordEnv
	}

	if len(password) == 0 || len(password) > protocol.MaxPassword {
		return "", fmt.Errorf("%s: the password must be 1 to %d bytes long", source, protocol.MaxPassword)
	}

	return password, nil
}

/*
@serverTLS returns nil if neither file is given.
*/
func serverTLS(certFile, keyFile string) (*tls.Config, error) {
	if certFile == "" && keyFile == "" {
		return nil, nil
	}

	if certFile == "" || keyFile == "" {
		return nil, errors.New("-tls-cert and -tls-key go together")
	}

	cert, err := tls.LoadX509KeyPair(certFile, keyFile)

	if err != nil {
		return nil, err
	}

	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}, nil
}

/*
@clientTLS returns nil if TLS is not asked for. With caFile only the
certificates in it are trusted, not those of the system.
*/
func clientTLS(enabled bool, caFile string) (*tls.Config, error) {
	if !enabled && caFile == "" {
		return nil, nil
	}

	cfg := &tls.Config{MinVersion: tls.VersionTLS13}

	if caFile == "" {
		return cfg, nil
	}

	pem, err := os.ReadFile(caFile)

	if err != nil {
		return nil, err
	}

	cfg.RootCAs = x509.NewCertPool()

	if !cfg.RootCAs.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s: no certificates found", caFile)
	}

	return cfg, nil
}
