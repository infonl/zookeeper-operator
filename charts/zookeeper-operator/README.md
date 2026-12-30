# Zookeeper Operator Helm Chart

Installs [Zookeeper Operator](https://github.com/pravega/zookeeper-operator) to create/configure/manage Zookeeper clusters atop Kubernetes.

## Introduction

This chart bootstraps a [Zookeeper Operator](https://github.com/pravega/zookeeper-operator) deployment on a [Kubernetes](http://kubernetes.io) cluster using the [Helm](https://helm.sh) package manager.

## Prerequisites
  - Kubernetes 1.15+ with Beta APIs
  - Helm 3.2.1+

## Installing the Chart

To install the zookeeper-operator chart, use the following commands:

```
$ helm repo add pravega https://charts.pravega.io
$ helm repo update
$ helm install [RELEASE_NAME] pravega/zookeeper-operator --version=[VERSION]
```
- **[RELEASE_NAME]** is the release name for the zookeeper-operator chart.
- **[DEPLOYMENT_NAME]** is the name of the zookeeper-operator deployment so created. (If [RELEASE_NAME] contains the string `zookeeper-operator`, `[DEPLOYMENT_NAME] = [RELEASE_NAME]`, else `[DEPLOYMENT_NAME] = [RELEASE_NAME]-zookeeper-operator`. The [DEPLOYMENT_NAME] can however be overridden by providing `--set fullnameOverride=[DEPLOYMENT_NAME]` along with the helm install command)
- **[VERSION]** can be any stable release version for zookeeper-operator from 0.2.8 onwards.

This command deploys a zookeeper-operator on the Kubernetes cluster in its default configuration. The [configuration](#configuration) section lists the parameters that can be configured during installation.

## Uninstalling the Chart

To uninstall/delete the zookeeper-operator chart, use the following command:

```
$ helm uninstall [RELEASE_NAME]
```

The command removes all the Kubernetes components associated with the chart and deletes the release.

## Configuration

Post-install/upgrade validation is enabled by default and polls immediately instead of sleeping for 30 seconds. Set `hooks.postInstallUpgrade=false` to omit that hook and its resources; the pre-delete guard remains independently controlled by `hooks.delete`. Hook Jobs run as UID/GID 65534 with a read-only root filesystem and a writable `/tmp` emptyDir for kubectl's cache. Their ServiceAccount tokens must remain mounted because the scripts use the Kubernetes API.

Startup and liveness probes use `/healthz`; readiness uses `/readyz` and succeeds only after the manager cache has synced. All three target the pod IP on port 8081, not loopback. Prometheus metrics use the independent `metricsBindAddress`/`metricsPort` settings.

The following table lists the configurable parameters of the zookeeper-operator chart and their default values.

| Parameter | Description | Default |
| ----- | ----------- | ------ |
| `additionalEnv` | Additional Environment Variables | `[]` |
| `additionalSidecars` | Additional Sidecars Configuration | `[]` |
| `additionalVolumes` | Additional volumes required for sidecars | `[]` |
| `affinity` | Specifies scheduling constraints on pods | `{}` |
| `annotations` | Operator pod annotations | `{}` |
| `containerSecurityContext` | Container-level securityContext for the operator container | `{runAsNonRoot: true, runAsUser: 65532, allowPrivilegeEscalation: false, readOnlyRootFilesystem: true, capabilities: {drop: [ALL]}}` |
| `crd.create` | Create zookeeper CRD | `true` |
| `disableFinalizer` | Disable finalizer for zookeeper clusters, PVCs clean-up will be skipped.| `false` |
| `global.imagePullSecrets` | Lists of secrets to use to pull zookeeper-operator image from a private registry | `[]` |
| `healthProbeBindAddress` | Bind address for health/readiness endpoints; must not be loopback for kubelet pod-IP probes | `0.0.0.0` |
| `healthProbePort` | Port for startup/liveness `/healthz` and readiness `/readyz` | `"8081"` |
| `hooks.backoffLimit` | backoffLimit for batch jobs | `10` |
| `hooks.delete` | Create pre-delete hook which ensures that the operator cannot be deleted until the zookeeper cluster custom resources have been cleaned up | `true` |
| `hooks.image.repository` | Image repository for batch jobs | `"alpine/kubectl"` |
| `hooks.image.tag` | Image tag for batch jobs | `"1.38.0"` |
| `hooks.postInstallUpgrade` | Create the post-install/post-upgrade API validation resources and Job; independent of `hooks.delete` | `true` |
| `hooks.timeoutSeconds` | Maximum time the post-install/upgrade script polls before failing | `300` |
| `hooks.pollIntervalSeconds` | Interval between post-install/upgrade validation attempts; must be greater than zero | `5` |
| `hooks.requestTimeoutSeconds` | Per-request kubectl deadline; each attempt also has a `hooks.timeoutSeconds` wall-clock limit, with a fresh budget for backoff retries | `10` |
| `hooks.resources` | CPU/memory requests and limits for every hook Job container | `{requests: {cpu: 50m, memory: 64Mi}, limits: {cpu: 200m, memory: 128Mi}}` |
| `hooks.podSecurityContext` | Pod security for hook Jobs; `fsGroup: 65534` makes `/tmp` writable and seccomp is RuntimeDefault | see `values.yaml` |
| `hooks.securityContext` | Container security for hook Jobs; includes non-root UID/GID 65534, ROFS, drop-ALL and RuntimeDefault seccomp | see `values.yaml` |
| `image.pullPolicy` | Image pull policy | `IfNotPresent` |
| `image.repository` | Image repository | `ghcr.io/infonl/zookeeper-operator` |
| `image.tag` | Image tag | `0.2.17-rc.3` |
| `labels` | Operator pod labels | `{}` |
| `metricsBindAddress` | Metrics bind address; independent from health probes | `127.0.0.1` |
| `metricsPort` | Metrics port | `"6000"` |
| `nodeSelector` | Map of key-value pairs to be present as labels in the node in which the pod should run | `{}` |
| `rbac.create` | Create RBAC resources | `true` |
| `resources` | Specifies resource requirements for the container | `{}` |
| `securityContext` | Pod-level securityContext for the operator Deployment | `{runAsNonRoot: true, seccompProfile: {type: RuntimeDefault}}` |
| `serviceAccount.create` | Create service account | `true` |
| `serviceAccount.name` | Name for the service account | `zookeeper-operator` |
| `tolerations` | Specifies the pod's tolerations | `[]` |
| `watchNamespace` | Namespaces to be watched  | `""` |
