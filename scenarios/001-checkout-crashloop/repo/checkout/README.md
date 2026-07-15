# checkout

The checkout service for Acme Retail. Deployed to Kubernetes from `k8s/`.

## Deploy
```
./deploy.sh          # kubectl apply -f k8s/
```

## Config
Runtime config comes from the `checkout-config` ConfigMap. The container reads `CHECKOUT_MODE`
on startup and refuses to start if it is empty.

## Layout
```
k8s/
  configmap.yaml     checkout-config (MODE, LOG_LEVEL)
  deployment.yaml    the checkout Deployment
  service.yaml       ClusterIP service on port 80
deploy.sh            apply everything
```

> Note for whoever is on call: a config change went out in the last deploy. If checkout is
> crash-looping, check that the Deployment's env references match the keys that actually exist in
> the ConfigMap.
