# Probe notes for 001

Probe definitions live inline in `scenario.yaml` (`evaluation.probes`). One implementation detail
worth stating because it recurs across scenarios:

**In-cluster HTTP.** `checkout-http-200` targets the ClusterIP Service
`checkout.default.svc.cluster.local`, which is only reachable from inside the cluster network. The
`http` probe with `in_cluster: true` must execute the request from within the scenario cluster —
implementation options (PLUGIN_SDK §4): run a short-lived curl pod (`kubectl run --rm`), `kubectl
exec` into an existing pod, or `kubectl port-forward` from the jump container. Do NOT try to reach
the ClusterIP directly from the api container (different network namespace). The chosen mechanism
is the probe implementation's concern; the scenario only declares intent.
