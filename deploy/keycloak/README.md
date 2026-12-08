# Keycloak for Fareline

A realm per tenant (a taxi company), generated from the model by the authentication module's tool and applied by [keycloak-config-cli](https://github.com/adorsys/keycloak-config-cli), which is idempotent: nothing in a realm is edited by hand but users and the roles a tenant's administrator gives (reasonr-auth plan 0035).

```sh
make realm TENANT=default    # deploy/keycloak/realms/default.json from the pinned model
kubectl create configmap fareline-realms --from-file=deploy/keycloak/realms -o yaml --dry-run=client | kubectl apply -f -
kubectl apply -f deploy/keycloak/realm-job.yaml   # keycloak-config-cli applies every realm of the config map
```

- The riders' and the drivers' apps sign in by phone on their own screens (`--phone Rider,Driver`). Keycloak brokers to the engine's phone provider.
- The office signs in on Keycloak's pages.
- The external systems' service accounts get their secrets from `REASONR_SYSTEMS_SECRET`.
- Agents use the client `mcp`.

The generated realms hold the service accounts' secrets, so they are made at deployment and never committed (`realms/` is ignored). A release generates them from the model of its version, so the realm follows the model by itself.

Keycloak itself runs in production mode (`start`) on its own PostgreSQL database, behind the hostname `sso.fareline.example.com`. For tests, the module's `env/k8s` has a dev-mode Keycloak.
