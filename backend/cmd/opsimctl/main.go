// opsimctl — a tiny standalone control panel for the opsim compose PLATFORM.
// It lives OUTSIDE the stack (a UI served by the stack cannot start/stop the
// stack), shelling `docker compose` from the repo directory. stdlib only.
//
//	opsimctl              # serve the control page on 127.0.0.1:8090
//	opsimctl -addr :9000  # different port
//	opsimctl -dir /path   # repo dir holding docker-compose.yml (default: cwd)
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"strings"
)

var repoDir string

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "listen address (localhost only)")
	flag.StringVar(&repoDir, "dir", ".", "repo directory containing docker-compose.yml")
	flag.Parse()

	http.HandleFunc("/", page)
	http.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		up, all := status()
		_, _ = fmt.Fprintf(w, "%d/%d services up: %s", len(up), len(all), strings.Join(up, " "))
	})
	http.HandleFunc("/up", action("up", "-d"))
	http.HandleFunc("/down", action("down"))
	http.HandleFunc("/restart", action("restart"))

	log.Printf("opsimctl: control panel on http://%s (repo: %s)", *addr, repoDir)
	log.Fatal(http.ListenAndServe(*addr, nil))
}

func action(args ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		out, err := compose(args...)
		if err != nil {
			http.Error(w, "compose "+strings.Join(args, " ")+": "+err.Error()+"\n"+out, http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprintf(w, "compose %s ok", strings.Join(args, " "))
	}
}

func compose(args ...string) (string, error) {
	cmd := exec.Command("docker", append([]string{"compose"}, args...)...)
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// status returns (running service names, all service names). Pure set logic.
func status() (up, all []string) {
	if o, err := compose("config", "--services"); err == nil {
		all = strings.Fields(o)
	}
	if o, err := compose("ps", "--services", "--status", "running"); err == nil {
		up = strings.Fields(o)
	}
	return runningSubset(up, all), all
}

// runningSubset keeps only the "up" names that are real services (defensive
// against ps listing extra rows). Extracted so it has one runnable check.
func runningSubset(up, all []string) []string {
	set := map[string]bool{}
	for _, a := range all {
		set[a] = true
	}
	var out []string
	for _, u := range up {
		if set[u] {
			out = append(out, u)
		}
	}
	return out
}

const html = `<!doctype html><meta charset=utf-8><title>∞ opsim · platform control</title>
<link rel="icon" href="data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'><text x='16' y='25' font-size='26' text-anchor='middle' fill='%23ffb000'>∞</text></svg>">
<style>body{background:#0a0c0b;color:#c8d0cc;font:14px ui-monospace,monospace;max-width:820px;margin:40px auto;padding:0 20px}
h1{color:#ffb000;letter-spacing:.1em}h1 .inf{font-size:1.15em}.sub{font-size:12.5px;color:#8a938d;white-space:nowrap}
button{background:#161a18;color:#c8d0cc;border:1px solid #2a302c;padding:10px 18px;font:inherit;cursor:pointer;margin:4px}
button:hover{border-color:#ffb000}#s{margin-top:20px;padding:12px;border:1px solid #2a302c;background:#0f1210;min-height:20px}
.up{color:#46c880}.down{color:#ff4b41}</style>
<h1><span class=inf>∞</span> opsim · platform control</h1>
<p class=sub>Start / stop the entire local stack — postgres · redis · gitea · registry · api · web · runner.</p>
<button onclick=act('up')>▶ Start platform</button>
<button onclick=act('restart')>⟳ Restart</button>
<button onclick=act('down')>■ Stop platform</button>
<button onclick=refresh()>status</button>
<div id=s>…</div>
<p><a href="http://127.0.0.1:5173" style="color:#ffb000">open the console →</a> (once started)</p>
<script>
async function refresh(){let r=await fetch('/status');let t=await r.text();
document.getElementById('s').innerHTML='<span class="'+(t.startsWith('0/')?'down':'up')+'">'+t+'</span>'}
async function act(a){
if(a==='down'&&!confirm('Stop the entire platform? Active sessions and the console will go down.'))return;
document.getElementById('s').textContent=a+'…';
try{let r=await fetch('/'+a,{method:'POST'});document.getElementById('s').textContent=await r.text()}catch(e){document.getElementById('s').textContent=e}
setTimeout(refresh,1500)}
refresh();setInterval(refresh,5000)
</script>`

func page(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html")
	_, _ = fmt.Fprint(w, html)
}
