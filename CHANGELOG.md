# Changelog

All notable changes to this fork of
[pravega/zookeeper-operator](https://github.com/pravega/zookeeper-operator) are
listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and versions follow [Semantic Versioning](https://semver.org/).

Images are published as `ghcr.io/infonl/zookeeper-operator` and
`ghcr.io/infonl/zookeeper`. Helm charts are published as
`oci://ghcr.io/infonl/charts/zookeeper-operator` and
`oci://ghcr.io/infonl/charts/zookeeper`. All four use the version below as
their tag.

Release candidates (`X.Y.Z-rc.N`) are test builds of the next version. They
do not move the `latest` image tag. Install one with its exact version: Helm
needs `--version X.Y.Z-rc.N` or `--devel`.

## [Unreleased] - 0.2.17

Security and maintenance release, including AdminServer and hook hardening,
operator health probes, and safer upgrade validation. No new
`ZookeeperCluster` CRD field is required; several chart values are added for
health and hook controls.

Release candidates: `0.2.17-rc.1`, `0.2.17-rc.2`, `0.2.17-rc.3`.

### Security

- Operator built with **Go 1.26.12** (was 1.26.9). Fixes GO-2026-6809
  (CVE-2026-111943, `crypto/x509`), GO-2026-6859, GO-2026-7049,
  GO-2026-7039, GO-2026-7037, and the standard library part of GO-2026-7052
  and GO-2026-7051 (`net/http`, `mime/multipart`).
- **golang.org/x/net v0.65.0** (was v0.61.0). Fixes CVE-2026-78661
  (`x/net/html`), GO-2026-7052 and GO-2026-7051. The other `golang.org/x/*`
  modules move to their current releases.
- ZooKeeper **3.9.7** (was 3.9.5). Includes the Netty 4.1.138 and Jackson
  2.22.3 security updates, CVE-2026-89044, CVE-2026-91776 and
  CVE-2026-91777 fixes, and removal of the default TLS cipher overrides.
- ZooKeeper image Java overrides move to **Netty 4.1.142.Final**,
  **Jackson 2.22.4** and **JLine 3.30.17** for current security fixes,
  including CVE-2026-77422. Logback 1.5.38 remains current.
- ZooKeeper image: **snappy-java 1.1.10.13** replaces the 1.1.10.5 jar that
  ZooKeeper 3.9.7 ships. Fixes CVE-2026-108106 and CVE-2026-93451.
- ZooKeeper image rebuilt on current Ubuntu 24.04 packages. Fixes glibc
  CVE-2026-136270 and shadow (`login`, `passwd`) CVE-2026-150246.
- Helm hook image **`alpine/kubectl` 1.38.0** (was 1.34.2) in both charts.
  1.34.2 had more than 90 fixable HIGH/CRITICAL findings (Alpine 3.22
  packages and the Go 1.24 standard library in kubectl). 1.38.0 has 5 left.
- ZooKeeper's Jetty-backed **AdminServer is disabled by default**. Existing
  `spec.config.additionalConfig` with `admin.enableServer: "true"` is the
  opt-in, so ZAC/Solr Operator does not need a new CRD field. Dedicated and
  headless `:8080` resources are created only after opt-in; stale owned
  Services are removed when disabled. Custom AdminServer ports are preserved
  across disable/re-enable cycles.
- Prometheus remains independent on `:7000` and the headless Service's
  `tcp-metrics` port. AdminServer disablement reduces exposure but does not
  remove the Jetty findings from the separate metrics server.
- All three hook Jobs default to non-root UID/GID 65534, no privilege
  escalation, drop-ALL, RuntimeDefault seccomp and a read-only root filesystem.
  An `fsGroup`-writable `/tmp` emptyDir provides kubectl's cache/home.

### Changed

- ZooKeeper 3.9.7 adds the configurable `zookeeper.multiRead.maxOps` and
  `zookeeper.multiRead.maxResponseBytes` limits. Their upstream defaults are
  1000 operations and 64 MB respectively.
- `DefaultZkContainerVersion`, the default ZooKeeper image tag the operator
  uses when `spec.image.tag` is not set, follows the release version.
- The operator exposes `/healthz` and `/readyz` on pod-IP `:8081`, with
  startup, liveness and readiness probes. Readiness checks the actual
  ZookeeperCluster, StatefulSet, Service and Pod informers rather than only
  process health. Metrics keep their independent bind address and port.
- Both charts add `hooks.postInstallUpgrade`, polling/request timeouts,
  `hooks.resources` and pod/container security values. Polling replaces the
  fixed 30-second sleep; positive values are validated and each attempt has a
  wall-clock deadline without consuming the backoff retries' budgets.
  `hooks.delete` remains the independent pre-delete switch.
- The operator chart adds `healthProbeBindAddress` and `healthProbePort`.
  Hook ServiceAccount tokens remain mounted because the scripts require the
  Kubernetes API.
- The operator's build stage uses `golang:1.26.12-alpine3.24`. No golang
  1.26.12 image is published for Alpine 3.23. The final operator image is
  still `distroless/static-debian12:nonroot`.

### CI

- E2E runs on Kubernetes 1.37 with kind v0.33.0 (was Kubernetes 1.23 on
  minikube) (#8).
- E2E is split into 9 parallel specs. A release of a commit that already has
  a green CI run skips E2E and publishes after the unit tests (#7).

### Upgrade notes

- ZooKeeper 3.9.7 removes the default TLS cipher overrides and adds the
  multiRead limits described above. Review custom TLS cipher configuration and
  any multiRead workload before upgrading.
- **Existing AdminServer users must opt in before upgrading.** Set
  `spec.config.additionalConfig["admin.enableServer"] = "true"` (or the equivalent
  Helm `config.additionalConfig`) on every cluster that needs the old default-on
  behavior. Without that key, RC3 disables AdminServer, removes its generated
  pod/Service ports and deletes the operator-owned dedicated Service. Custom
  ports remain in the CR for a later opt-in. Verify Prometheus on `:7000` and
  the headless `tcp-metrics` port after the rolling restart.
- The operator now listens for health probes on pod-IP `:8081`. Keep that port
  reachable from the kubelet/node path in any NetworkPolicy. This is separate
  from the metrics bind address, which remains loopback-only by default.
- The hook jobs now run kubectl 1.38. kubectl officially supports an API
  server one minor version older or newer, so 1.37 to 1.39. The hook scripts
  use `kubectl get` with per-request and per-attempt deadlines. On an older
  cluster, test the chart install and uninstall first, or set
  `hooks.image.tag` to a kubectl version that matches the cluster. Set
  `hooks.postInstallUpgrade=false` only when the post-install/upgrade validation
  is intentionally not wanted; `hooks.delete` controls pre-delete separately.
- The ZooKeeper image changes, so the operator restarts each ZooKeeper pod
  in turn. With a single replica, Solr can lose its ZooKeeper session during
  the restart. Restart the Solr pods afterwards, or run 3 ZooKeeper replicas.

## [0.2.16] - 2026-10-12

First release of this fork: CVE remediation of the operator, the ZooKeeper
image and CI (#4, #5).

### Security

- ZooKeeper image re-based on `eclipse-temurin:25-jre-noble` (Ubuntu 24.04,
  Java 25 LTS), with the ZooKeeper 3.9.5 distribution from the official
  image. CVE-fixed replacements for the bundled netty, jackson, jline and
  logback jars. `gosu` replaced by `setpriv`. The remaining suppressions
  (Jetty 9.4) are documented in `SECURITY.md` and `.trivyignore`.
- Operator built with Go 1.26.9 and current `golang.org/x/*` modules.
  govulncheck reports no findings.

### Changed

- ZooKeeper pods run as non-root by default (uid/gid 1000, `fsGroup: 1000`,
  `fsGroupChangePolicy: OnRootMismatch`) when `spec.pod.securityContext` is
  not set. This needs a ZooKeeper image of pravega 0.2.15 or later, or this
  fork's image.
- `DefaultZkContainerVersion` is `0.2.16`.

### CI

- Weekly and per-PR security scans: Trivy for the repository and both
  images, and govulncheck.
- E2E on Ginkgo v2 with `-ginkgo.fail-on-empty`.
- Pre-releases no longer move the `latest` image tag.

[Unreleased]: https://github.com/infonl/zookeeper-operator/compare/v0.2.16...HEAD
[0.2.16]: https://github.com/infonl/zookeeper-operator/releases/tag/v0.2.16
