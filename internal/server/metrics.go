package server

import (
	"bytes"
	"fmt"
	"net"
	"net/http"

	"github.com/sparewheel/glovebox/protocol"
)

/*
@ListenMetrics opens a listener for MetricsHandler. The metrics have neither a
password nor TLS, so other than loopback addresses need public.
*/
func ListenMetrics(addr string, public bool) (net.Listener, error) {
	tcpAddr, err := net.ResolveTCPAddr("tcp", addr)

	if err != nil {
		return nil, err
	}

	if !public && !tcpAddr.IP.IsLoopback() {
		return nil, fmt.Errorf("refusing to serve metrics on %q: they have no password, so only loopback addresses are allowed", addr)
	}

	ln, err := net.ListenTCP("tcp", tcpAddr)

	if err != nil {
		return nil, err
	}

	return ln, nil
}

/*
@MetricsHandler serves GET /metrics in the Prometheus text format.
*/
func (s *Server) MetricsHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		list, err := s.stats(r.Context())

		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)

			return
		}

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Write(s.renderMetrics(list))
	})

	return mux
}

func (s *Server) renderMetrics(list []stat) []byte {
	var b bytes.Buffer

	header := func(name, kind, help string) {
		fmt.Fprintf(&b, "# HELP glovebox_%s %s\n# TYPE glovebox_%s %s\n", name, help, name, kind)
	}

	header("build_info", kindGauge, "The version of the server.")
	fmt.Fprintf(&b, "glovebox_build_info{version=%q} 1\n", s.cfg.Version)

	for _, st := range list {
		if st.kind == kindText {
			continue
		}

		header(st.name, st.kind, st.help)
		fmt.Fprintf(&b, "glovebox_%s %s\n", st.name, st.value)
	}

	header("commands_total", kindCounter, "Commands received.")

	for op := range s.counters.commands {
		if n := s.counters.commands[op].Load(); n > 0 {
			fmt.Fprintf(&b, "glovebox_commands_total{command=%q} %d\n", protocol.Op(op).String(), n)
		}
	}

	return b.Bytes()
}
