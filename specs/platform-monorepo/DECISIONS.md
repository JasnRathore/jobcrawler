# Platform decisions

## Accepted decisions

| Decision | Choice | Consequence |
|---|---|---|
| Catalog scope | One global public catalog | There are no public user tenants or accounts. |
| User saves | Local per installation | Saves never synchronize between web, Windows, or Android. |
| Admin applications | Separate `apps/web` and `apps/admin` Vercel projects | Public and privileged browser code deploy separately. |
| Admin identity | Auth0 with mandatory MFA | The gateway maps one approved group claim to super-admin. |
| Admin authorization | Super-admin or global named grants | Ordinary admins deny by default. |
| Control plane | One modular Go service | Public JSON and runner gRPC remain separate modules. |
| Runner transport | Protobuf gRPC over mTLS | Browser clients never receive runner-control contracts. |
| Data stores | Separate Turso control and jobs data planes | Runners never connect to Turso. |
| Coordination | Upstash Redis | Redis state is reconstructable and never authoritative for leases. |
| Backup | Client-encrypted export in Cloudflare R2 | R2 is independent of the Turso account. |
| Workloads | Signed GHCR OCI digests | The control plane admits only cataloged and attested digests. |
| First runner host | Per-user Windows client | The runner starts at operating-system sign-in. |
| Android | Search and local saves only | Android workloads wait for an equivalent sandbox. |
| Scheduling | Automatic queue dispatch | Refreshes outrank campaigns. |
| Campaign distribution | Adaptive expiring range leases | Partial completion records intervals and reissues only remainders. |
| Provider budget | One global budget per provider | More devices do not increase provider request pressure. |
| Provider restrictions | Cooldown on rate limit, stop on access-control signal | An authorized admin resumes a stopped provider. |
| Protocol support | Current and previous two versions | Older runners receive a grace period before quarantine. |
| UI sharing | Tauri shells with one shared React/shadcn public UI | Web and Windows reuse client components through injected function props; Android reuses them if its Tauri Mobile proof passes. Next.js server code is not shared. |
| Recovery | 24-hour recovery point, four-hour recovery time | Quarterly non-production restore drill proves the target. |

## Deliberately unresolved choices

| Decision | Owner | Evidence needed before selection |
|---|---|---|
| mTLS gateway exact configuration | Platform operator | Cloud Run proof of gRPC, certificate identity propagation, denial path, revocation control, and monthly cost. |
| Auth0 super-admin group identifier | Identity operator | Auth0 Action test that adds `https://platform.example/admin_groups` and gateway test of an exact configured group ID. |
| Certificate authority and lifetime | Platform operator | Successful enrollment, rotation, denial, and compromise-revocation test. |
| Audit checkpoint and policy signing-key service | Platform operator | Key custody, Ed25519 support, rotation, public-key distribution, and restore procedure. |
| Cursor encryption-key custody and rotation | Platform operator | AES-256-GCM encrypt/decrypt test, active/decrypt-only rotation, and expired-cursor denial test. |
| Turso and Upstash paid plans | Platform operator | Measured storage, command, bandwidth, and recovery requirements. |
| Backup export schedule, archive wrapping-key service, and key rotation | Platform operator | Envelope-encryption restore drill, key-custody evidence, and recovery-point measurement. |
| Windows OCI runtime and isolation | Platform operator | Managed-device pilot with install, cancellation, cleanup, update, rollback, and disable tests. |
| Android Tauri Mobile versus fallback-native shell | Android client owner | WebView compatibility, accessibility, reduced motion, packaging, offline behavior, and local-save proof using the shared public UI. |
| Numeric runner, provider, release, and cost policy values | Permitted administrator | Benchmark evidence and approved policy version. |

No implementation may replace an unresolved choice with an undocumented default. A proof gate records the selected value, evidence, owner, and rollback plan before production use.
