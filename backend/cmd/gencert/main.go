// gencert: scenario-author tool. Generates a self-signed TLS cert and prints
// the Kubernetes secret data + SHA-256 fingerprint used by the CertExpiry
// controller's initial_fingerprint param (SIMULATION_ENGINE §3.3).
//
// Usage: go run ./cmd/gencert -cn payments.default.svc.cluster.local -days 3650
package main

import (
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"time"

	"opsim.dev/opsim/backend/internal/sim"
)

func main() {
	cn := flag.String("cn", "example.default.svc.cluster.local", "certificate CommonName / DNS SAN")
	days := flag.Int("days", 3650, "validity in days from now")
	flag.Parse()

	pair, err := sim.GenerateCert(*cn, time.Now().Add(-time.Hour), time.Now().Add(time.Duration(*days)*24*time.Hour))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cert, err := sim.ParseCertPEM(pair.CertPEM)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("# cn=%s notAfter=%s\n", *cn, cert.NotAfter.Format(time.RFC3339))
	fmt.Printf("fingerprint: %s\n", sim.Fingerprint(cert))
	fmt.Printf("tls.crt: %s\n", base64.StdEncoding.EncodeToString(pair.CertPEM))
	fmt.Printf("tls.key: %s\n", base64.StdEncoding.EncodeToString(pair.KeyPEM))
}
