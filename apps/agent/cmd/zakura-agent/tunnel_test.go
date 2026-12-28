package main

import (
	"crypto/x509"
	"flag"
	"os"
	"testing"

	"github.com/Moonrend/Zakura/apps/agent/transport"
)

// Launched by the server integration test. Give only this subprocess a test
// system trust store, including on platforms where SSL_CERT_FILE is ignored.
func TestDeviceTunnelProcess(t *testing.T) {
	path := os.Getenv("ZAKURA_TEST_PUBLIC_ROOT")
	if path == "" {
		t.Skip("requires server fixture")
	}
	roots, err := transport.Roots(path)
	if err != nil {
		t.Fatal(err)
	}
	x509.SetFallbackRoots(roots)
	os.Args = append([]string{os.Args[0]}, flag.Args()...)
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	main()
}
