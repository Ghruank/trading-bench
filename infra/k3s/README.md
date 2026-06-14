# K3s deployment

Kubernetes manifests for running trading-bench on a single-node (or small)
**K3s** cluster. This is the "Phase 6" K8s target; for local hacking the
`docker-compose` stack (`make dev-up`) is simpler.

```
infra/k3s/
  namespace.yaml            trading-bench namespace
  configmap.yaml            trading-bench-config (broker/redis/timescale DNS)
  secrets.yaml              trading-bench-secrets (timescaledb password — DEMO ONLY)
  deployments/              one Deployment per component (+ PVCs/init for stateful)
  services/                 ClusterIP Services for components with listeners
  hpa/                      bot-worker HorizontalPodAutoscaler (4→16)
  network-policies/         contestant-isolation NetworkPolicy
  kustomization.yaml        ties it all together in apply order
```

## Prerequisites

- **K3s** installed and `kubectl` pointed at it:
  ```bash
  curl -sfL https://get.k3s.io | sh -
  export KUBECONFIG=/etc/rancher/k3s/k3s.yaml   # or ~/.kube/config
  kubectl get nodes
  ```
- **metrics-server** — bundled with K3s; required for the bot-worker HPA.
- **Docker** on the node for building images.
- **gVisor (runsc)** installed on the node — `sandbox-runner` runs contestant
  workloads under the `runsc` runtime over the node's Docker socket (DooD).

## 1. Build and load images

The app Deployments reference `trading-bench/<service>:latest` with
`imagePullPolicy: IfNotPresent`. Build them with that tag, then import them into
K3s's containerd (no registry needed):

```bash
# from repo root — build each service image with the trading-bench/ tag
docker build -t trading-bench/upload-api:latest          services/upload-api
docker build -t trading-bench/sandbox-runner:latest      services/sandbox-runner
docker build -t trading-bench/bot-coordinator:latest     services/bot-coordinator
docker build -t trading-bench/bot-worker:latest          services/bot-worker
docker build -t trading-bench/telemetry-ingester:latest  services/telemetry-ingester
docker build -t trading-bench/leaderboard-api:latest     services/leaderboard-api
docker build -t trading-bench/frontend:latest            frontend/leaderboard

# import into K3s containerd so IfNotPresent finds them locally
for s in upload-api sandbox-runner bot-coordinator bot-worker \
         telemetry-ingester leaderboard-api frontend; do
  docker save trading-bench/$s:latest | sudo k3s ctr images import -
done
```

Infra images (`redpanda`, `timescaledb`, `redis`) are public and pulled
automatically.

> **Alternative — local registry:** run a registry (`localhost:5000`), retag/push
> as `localhost:5000/trading-bench/<svc>`, point K3s at it via
> `/etc/rancher/k3s/registries.yaml`, and update the `image:` fields accordingly.

> **telemetry-ingester note:** its image must **bundle** the reference-engine
> binary at `/app/reference-engine` (the validator execs it). docker-compose
> bind-mounts it from the host; in K8s bake it into the image (or add an
> initContainer that copies it from a reference-engine image into a shared
> `emptyDir`). Without it, validation fails and correctness falls back to 0.5.

## 2. Apply

```bash
make k3s-apply          # kubectl apply -k infra/k3s/
```

Kustomize applies the namespace, config, secrets, PVCs, infra, services,
application tier, HPA, and NetworkPolicy.

## 3. Verify

```bash
make k3s-status                                   # kubectl get all -n trading-bench
kubectl get pods -n trading-bench -w             # wait for Running/Ready
kubectl get pvc  -n trading-bench                # timescaledb-data, redis-data Bound
kubectl get hpa  -n trading-bench                # bot-worker 4→16, current CPU%
kubectl logs deploy/telemetry-ingester -n trading-bench
```

ClusterIP services aren't reachable from outside the cluster — port-forward to
use them (or add an Ingress):

```bash
kubectl port-forward -n trading-bench svc/frontend 3000:3000        # dashboard
kubectl port-forward -n trading-bench svc/leaderboard-api 8090:8090 # REST/WS
kubectl port-forward -n trading-bench svc/upload-api 8081:8081      # submit
```

## 4. Scale the bot fleet

```bash
make k3s-scale-bots N=8        # kubectl scale deploy bot-worker --replicas=8
kubectl get hpa -n trading-bench   # or let the HPA scale 4→16 on CPU load
```

Each new replica joins the `bot-workers` consumer group and takes a share of the
load commands — the load tier scales horizontally.

## Known gaps / divergence from the built system

- **Contestant workloads use DooD, not pods.** `sandbox-runner` builds and runs
  contestants via the node's Docker socket (hence `privileged: true` +
  `docker.sock` mount). The `contestant-isolation` NetworkPolicy targets
  `role=contestant` *pods* — it only takes effect once sandbox-runner is adapted
  to schedule contestants as labelled K8s pods (`runtimeClassName: gvisor`),
  which is the K8s-native end state. gVisor is the kernel isolation boundary
  either way.
- **External access** is via `port-forward`/Ingress (services are ClusterIP).
- **Frontend `PUBLIC_*`** are baked at image-build time; set them to the
  externally-reachable leaderboard-api URL when building `trading-bench/frontend`.
- **Resource profile**: app services use the 100m/128Mi → 500m/512Mi default;
  Redpanda is bumped (512Mi would OOM it) and bot-worker/sandbox-runner get
  higher CPU/memory ceilings per their workload.
- **Secrets** are demo-only base64 — use Sealed Secrets or Vault in production.
