package infra

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// ServiceProxy is a reverse proxy to an in-cluster HTTP service, routed through
// the Kubernetes API server's service-proxy endpoint (#4, embedded Grafana).
// It authenticates with the cluster's client cert from the kubeconfig — no new
// dependency, all methods, no port-forward process to babysit.
type ServiceProxy struct {
	rp *httputil.ReverseProxy
}

var (
	proxyMu    sync.Mutex
	proxyCache = map[string]*ServiceProxy{} // keyed by cluster+service
)

// ServiceReverseProxy builds (and caches) a reverse proxy to namespace/service
// on the given scheme+port, via <apiserver>/api/v1/namespaces/<ns>/services/
// <scheme:name:port>/proxy/. stripPrefix is removed from the incoming path.
func (p *Provider) ServiceReverseProxy(ref ClusterRef, namespace, scheme, service, port, stripPrefix string) (*ServiceProxy, error) {
	key := ref.Name + "|" + namespace + "|" + service + "|" + port
	proxyMu.Lock()
	defer proxyMu.Unlock()
	if sp, ok := proxyCache[key]; ok {
		return sp, nil
	}
	server, transport, err := restFromKubeconfig(ref.Kubeconfig)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(server)
	if err != nil {
		return nil, err
	}
	proxyPath := fmt.Sprintf("/api/v1/namespaces/%s/services/%s:%s:%s/proxy",
		namespace, scheme, service, port)

	rp := &httputil.ReverseProxy{
		Transport: transport,
		Director: func(r *http.Request) {
			r.URL.Scheme = base.Scheme
			r.URL.Host = base.Host
			r.Host = base.Host
			rest := strings.TrimPrefix(r.URL.Path, stripPrefix)
			if !strings.HasPrefix(rest, "/") {
				rest = "/" + rest
			}
			r.URL.Path = proxyPath + rest
		},
	}
	sp := &ServiceProxy{rp: rp}
	proxyCache[key] = sp
	return sp, nil
}

func (s *ServiceProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.rp.ServeHTTP(w, r) }

// restFromKubeconfig extracts the API server URL + a TLS client transport from
// a kubeconfig file (client-cert auth, which is what Kind emits).
func restFromKubeconfig(path string) (string, *http.Transport, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	var kc struct {
		Clusters []struct {
			Cluster struct {
				Server                   string `yaml:"server"`
				CertificateAuthorityData string `yaml:"certificate-authority-data"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
		Users []struct {
			User struct {
				ClientCertificateData string `yaml:"client-certificate-data"`
				ClientKeyData         string `yaml:"client-key-data"`
			} `yaml:"user"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal(raw, &kc); err != nil {
		return "", nil, err
	}
	if len(kc.Clusters) == 0 || len(kc.Users) == 0 {
		return "", nil, fmt.Errorf("kubeconfig %s: missing cluster/user", path)
	}
	caPEM, _ := base64.StdEncoding.DecodeString(kc.Clusters[0].Cluster.CertificateAuthorityData)
	certPEM, _ := base64.StdEncoding.DecodeString(kc.Users[0].User.ClientCertificateData)
	keyPEM, _ := base64.StdEncoding.DecodeString(kc.Users[0].User.ClientKeyData)

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return "", nil, fmt.Errorf("kubeconfig client cert: %w", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	return kc.Clusters[0].Cluster.Server, &http.Transport{
		TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: pool},
	}, nil
}
