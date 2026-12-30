# Security

## Reporting a vulnerability

Please report suspected vulnerabilities privately to the maintainers (see the
project's GitHub Security Advisories tab) rather than opening a public issue.

## Vulnerability scanning

CI (`.github/workflows/security.yaml`) fails the build on any **HIGH** or
**CRITICAL** finding, on every PR and weekly on a schedule:

| Job | Scans | Tool |
|-----|-------|------|
| `govulncheck` | operator Go code + module graph (call-graph aware) | `govulncheck` |
| `trivy-fs` | `go.mod`/`go.sum`, `docker/zu/gradle.lockfile`, IaC, secrets | Trivy |
| `trivy-image-operator` | the built operator image | Trivy |
| `trivy-image-zookeeper` | the built `pravega/zookeeper` image | Trivy |

Run the same checks locally:

```sh
make security-scan
```

Dependency bumps are automated via `.github/dependabot.yml` (Go modules, both
Dockerfiles, the `docker/zk-deps` Maven set, the `docker/zu` Gradle build, and
GitHub Actions).

## How the images are kept clean

### Operator image (`./Dockerfile`)

Pure Go, `distroless/static-debian12` base. Kept current by bumping `go.mod`
(the `go` directive tracks a supported Go release) and letting Dependabot move
the module and base-image versions. `govulncheck` is the gate.

### ZooKeeper image (`./docker`)

**OS base.** The official `zookeeper:3.9.7-jre-17` image is Ubuntu 22.04 and
carries ~50 unpatched OS CVEs with no jammy fix. `docker/Dockerfile` keeps the
exact ZooKeeper distribution and entrypoint from that image (via `COPY --from`)
but re-bases them on `eclipse-temurin:25-jre-noble` (Ubuntu 24.04, Java 25 LTS), then runs
`apt-get upgrade`. The upstream entrypoint's `gosu` (a Go 1.18 binary, 100+
stale stdlib CVEs) is rewritten to use `setpriv` from util-linux. Net result:
0 HIGH/CRITICAL, and the only residue is a handful of MEDIUM/LOW OS packages
for which **no fixed version exists yet** in any Ubuntu release.

**Bundled Java libraries.** The base image ships several jars with known HIGH
CVEs. Rather than hand-patching with `curl`, the build resolves CVE-fixed
replacements through Maven:

1. `docker/zk-deps/pom.xml` declares the fixed versions. A `dep-resolver`
   build stage runs `mvn package`, which downloads them from Maven Central
   **with checksum verification** and copies the full runtime closure to
   `/overrides`.
2. `docker/zk-lib-override.sh` swaps them into
   `/apache-zookeeper-3.9.7-bin/lib`, and **fails the build** if any expected
   jar is not present in the base image (guards against an upstream ZK image
   reorganising its bundled dependency set).

Currently overridden (all transitive deps pinned to the same version):

| Library | Base image | Overridden to | CVEs |
|---------|-----------|---------------|------|
| Netty (`netty-*`, not `tcnative`) | 4.1.138.Final | 4.1.142.Final | CVE-2026-89044, earlier Netty findings, and subsequent 4.1.x security fixes |
| Jackson (`jackson-*`) | 2.22.3 | 2.22.4 | CVE-2026-91776, CVE-2026-91777, earlier Jackson findings, and the current 2.22.x patch |
| JLine (`jline`) | 3.30.14 | 3.30.17 | CVE-2026-56740, CVE-2026-56741, CVE-2026-77422 |
| Logback (`logback-classic`, `logback-core`) + `slf4j-api` | 1.3.15 / 2.0.13 | 1.5.38 / 2.0.17 | CVE-2025-11226 (+ CVE-2026-1225, CVE-2026-9828, CVE-2026-10532 LOW) |
| snappy-java | 1.1.10.5 | 1.1.10.13 | CVE-2026-108106, CVE-2026-93451 and subsequent 1.1.10.x fixes |

The `zu.jar` helper is built with the Kotlin `1.9.25` plugin (was `1.5.31`,
whose `kotlin-stdlib` had CVE-2022-24329).

Keep the Netty version identical between `docker/zk-deps/pom.xml` and
`docker/zu/build.gradle.kts` (the `zu.jar` helper bundles Netty via the
ZooKeeper client). After changing `docker/zu/build.gradle.kts`, regenerate the
lock file:

```sh
make zu-lock   # writes docker/zu/gradle.lockfile
```

## Accepted risk: Eclipse Jetty 9.4.x

**Findings:** against `jetty-*-9.4.58.v20250814` bundled by the ZK base image
and used by ZooKeeper's AdminServer and Prometheus metrics provider:

- `CVE-2026-2332` (HIGH, jetty-http, request smuggling)
- `CVE-2026-10050` (HIGH, jetty-security, Digest-auth bypass)
- `CVE-2024-6763` (MEDIUM, jetty-http, ambiguous authority parsing)
- `CVE-2026-6790` (MEDIUM, jetty-server, response splitting)

Trivy's DB has, at times, both flagged and not flagged these against 9.4.58.
The `.trivyignore` entries are kept regardless so a DB change cannot silently
put the gate back to red; the analysis below stands either way.

**Why they are not fixed:**

- Jetty 9.4.x is community end-of-life. The fixed builds (9.4.60 / 9.4.63) are
  released **only to paid Eclipse "Jetty support" subscribers** and are not
  published to Maven Central, so they cannot be swapped in like the other jars.
- Jetty **10 and 11 are also EOL**. Their last public releases (10.0.26,
  11.0.26 on Maven Central) carry the *same* two CVEs - the fixes (10.0.28+,
  11.0.28+) are again subscriber-only. So a 10/11 jar swap buys nothing.
- Jetty **12** has public fixes, but it is a different servlet API
  (`jakarta.servlet`, `org.eclipse.jetty.ee10.*`). `zookeeper-server` and
  `zookeeper-prometheus-metrics` are compiled against Jetty 9.4 / `javax` and
  would need to be **recompiled from source** against Jetty 12 (plus swapping
  `io.prometheus:simpleclient_servlet` for its `_jakarta` variant). That is a
  maintained fork of three ZK modules until ZooKeeper 4.0 (Jetty 12) is GA -
  see "Moving to Jetty 12" below.

**Compensating controls:**

- AdminServer is disabled by default (`admin.enableServer=false`). An explicit
  `spec.config.additionalConfig["admin.enableServer"] = "true"` opts in through
  the existing CR channel, including ZAC/Solr Operator paths that cannot set a
  new CRD field. Only the opt-in creates the dedicated Service and headless
  `:8080` port; disabling removes stale Services during upgrade.
- `adminServerService.external` must stay `false` — no LoadBalancer for `:8080`.
- Prometheus on `:7000` is a **separate Jetty server** and remains enabled when
  AdminServer is disabled. The headless Service keeps `tcp-metrics`; restrict it
  to the actual monitoring scrapers and verify a real scrape after upgrades.
  Disabling AdminServer therefore reduces exposure but does not remove these
  Jetty CVEs from the metrics endpoint.
- The `zookeeper` chart ships an opt-in ingress `NetworkPolicy`
  (`networkPolicy.enabled=true`). It renders the configured ports, includes
  AdminServer only after opt-in, and always includes metrics. Review client and
  monitoring peers before enabling; policies are additive and CNI enforcement
  must be tested. Do not enable the generic policy unchanged everywhere.
- No Jetty HTTP Digest authentication configuration was found in the standard
  operator path. ZooKeeper's `digest` ACL provider is separate from Jetty HTTP
  Digest; low reachability is plausible, not proof that the CVE is impossible.

**Suppression:** `.trivyignore` (all four CVE ids).

**Review by 2026-12-01** — re-check for a public 9.4.x fix or ZooKeeper 4.0 GA,
and drop the suppression as soon as either lands.

### Moving to Jetty 12 (not done - tracked here)

If the compensating controls ever become insufficient, the path is:

1. Check out the `release-3.9.7` tag of `apache/zookeeper`.
2. Bump `jetty.version` to `12.0.x`; change `javax.servlet` → `jakarta.servlet`
   and `org.eclipse.jetty.servlet.*` → `org.eclipse.jetty.ee10.servlet.*` in
   `JettyAdminServer.java`; bump `javax.servlet-api` → `jakarta.servlet-api:6.x`.
3. In the `zookeeper-prometheus-metrics` module, swap
   `io.prometheus:simpleclient_servlet` → `simpleclient_servlet_jakarta`.
4. Rebuild `zookeeper-server`, `zookeeper-jute`,
   `zookeeper-prometheus-metrics`; run ZK's AdminServer + metrics tests.
5. Replace those 3 jars + all `jetty-*` / `javax.servlet-api` jars in
   `docker/zk-deps` + `docker/zk-lib-override.sh`.

Estimated 1-3 days plus an ongoing rebase burden on every ZK patch bump, for a
HIGH (not CRITICAL) finding that is already mitigated. Prefer waiting for
ZooKeeper 4.0.
