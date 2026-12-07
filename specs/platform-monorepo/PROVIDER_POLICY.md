# Provider policy

## Purpose

This policy governs every discovery and refresh request. It preserves the existing crawler rule that the platform uses only authorized provider and company-board access. It does not authorize access that a provider blocks or a team member has not approved.

## Provider admission

The control plane issues no permit for a provider until a permitted administrator records an approved `ProviderPolicy` version. The record contains:

```text
provider
approved_base_endpoints
allowed_request_methods
authorized_use_reference
terms_reviewed_at
terms_reviewed_by
global_budget_policy_version
request_header_policy_version
response_size_limit
access_control_signals
rate_limit_signals
approved_proxy_source_policy_version
signature
signature_key_version
```

An administrator with `campaigns.manage` submits the document fields through `ProviderPolicyService`. The control plane validates and signs them using the canonicalization and Ed25519 procedure in `OPERATIONS.md`; the caller never supplies a signature or private key. The approved endpoint list is the workload egress allowlist. Each entry is an HTTPS URL template whose only permitted substitution is the validated `{company_slug}` placeholder. `ActiveLease` carries that exact policy version and its `SignedPolicy` envelope. The runner verifies its signature before constructing the request URL from the canonical provider policy, provider, and company slug in the lease. It cannot turn a slug into an arbitrary URL, change the template host, or select another endpoint. `RunnerConfiguration` likewise carries the signed proxy-source policy rather than an unsigned URL list.

## Request rules

1. A runner obtains one provider permit before each provider request.
2. A runner sends no credentials, cookies, authorization header, or private user data to a provider.
3. A runner uses only the provider's approved endpoint and request method.
4. A runner stops work immediately when the local Settings disable control cancels its lease.
5. A proxy source list is centrally approved. A runner may fetch only those sources. Proxy pools remain local and short-lived.
6. A direct connection is allowed only after proxy transport failure exhausts the local pool. It has the same permit requirement and cannot follow a cooldown or provider stop.

## Provider signals

| Signal | Control-plane action | Runner action |
|---|---|---|
| `TRANSPORT_FAILURE` or `SERVER_ERROR` (no response or provider `5xx`) | Record local route failure. A retry requires another permit. | Report the typed signal and follow lease retry policy. |
| `RATE_LIMITED` (route-level `429`) | Record route cooldown. Preserve the global budget. | Do not reuse that local route until cooldown expires. |
| Repeated `RATE_LIMITED` evidence reaching `provider_cooldown_threshold` within the current observation window | Set provider to `cooling` until `cooldown_until`. | Stop new requests for that provider. |
| `UNAUTHORIZED`, `FORBIDDEN`, `NOT_ACCEPTABLE`, `PROXY_AUTH_REQUIRED`, `UNAVAILABLE_FOR_LEGAL_REASONS`, or `CHALLENGE` (`401`, `403`, `406`, `407`, `451`, or recognized challenge) | Set provider to `stopped`. | Stop provider work. Do not rotate route or use direct fallback. |
| `NOT_FOUND` (`404`) | Record a normal not-found observation. | Report result. |
| `MALFORMED_RESPONSE` (successful status with invalid payload) | Reject result as failed. | Report failure. Do not record a company or job. |

Only an administrator with `campaigns.manage` can resume a stopped provider after review. A provider cooldown resumes automatically only after its approved deadline.

## Verification

Every new provider policy needs:

- A contract test that proves URL construction accepts only validated provider and slug values.
- A fake-provider test for each signal in the table.
- A permit test that proves the global budget remains bounded when several runners request permits concurrently.
- A test that access-control signals cancel current provider work and block new permits.
- A review record that names the authorized use and terms source.
