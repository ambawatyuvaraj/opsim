# orders

Order intake service. Deployed from `k8s/orders.yaml`.

Note from the night shift: we shipped a build behind the `LEAK` feature flag
last sprint. If memory starts climbing, check what that flag is set to on the
Deployment — and if you change it, change it HERE and redeploy, not just live.
The memory limit was sized for the old build.
