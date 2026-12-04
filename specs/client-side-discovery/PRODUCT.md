# Client-side discovery and job refresh

Figma: none provided (no mock supplied; the surface is a consent toggle, a status card, and a search-result action).

## Summary

Let visitors' browsers take a bounded share of the crawler's outbound work: checking whether company boards exist and refreshing their job listings. Work runs in two modes — on-demand when a visitor searches for a company that is not indexed, and an opt-in background worker that donates idle requests while a tab is open. Trusted server-side code remains the only writer and re-verifies every result; the Go crawler remains the source of truth for job normalization and indexing.

## Problem

Today every discovery check and job refresh leaves from the operator's machine or proxy pool. Coverage is therefore limited by one egress, the operator's willingness to run long jobs, and provider rate limits. Visitors are already on the site, and the supported job-board APIs are public and CORS-enabled, so their browsers can make the same requests from their own network addresses without the operator being involved.

## Goals

- Increase discovery and job-refresh coverage without the operator running every check.
- Keep untrusted client input from corrupting the shared index.
- Preserve provider politeness: no bypassing rate limits, access controls, or terms.
- Make background participation transparent, capped, and immediately revocable.
- Leave existing CLI and dashboard behavior unchanged unless client work is explicitly enabled.

## Non-goals

- Guaranteeing full brute-force coverage; the candidate space is far larger than any realistic client pool.
- Using client addresses to evade a provider's rate limit, block, or access-control response.
- Sending credentials, cookies, private data, or authenticated requests from clients.
- Continuing work after the tab is closed (a service worker is not a reliable scheduler).
- Replacing the Go crawler as the trusted writer of `indexed_jobs` and `provider_companies`.
- Adding a public queue that clients can use to fetch arbitrary URLs.

## Behavior

### Surfaces and defaults

1. Client work has two independent modes: **on-demand discovery**, available to every visitor without a persistent opt-in, and **background work**, which is opt-in and off by default.

2. The job browser shows a background-work control with at least these states: off, on, paused by the visitor, paused because no work is available, paused by a provider restriction, and unavailable because the browser cannot support it. The current state and the reason are always visible without opening a settings page.

3. The control includes a plain-language disclosure that background work uses the visitor's network connection to request public job-board data and can be stopped at any time. Enabling it is a single explicit action; it is never enabled by default, by a query parameter, or by visiting a particular page.

4. On-demand discovery is not background work and does not require the background toggle. It runs only after the visitor explicitly asks to check a company.

### On-demand discovery

5. When a search returns no indexed company that matches the query, the results area offers a "Check live for this company" action. The action is not offered while the query is empty, while a search is still loading, or when the query is clearly a job title, location, or filter rather than a company name.

6. Activating the action generates the same slug variants the crawler would generate for that name (lowercased, suffix-stripped, joined, hyphenated, and `hq`/`inc`/`careers` forms) and checks them against the supported providers. The visitor sees which providers are being checked and a cancel control.

7. On-demand checks are bounded: at most 15 candidate requests per activation and at most 60 per browser per hour. Repeated activations for the same normalized company within a short cooldown reuse the previous outcome instead of re-checking.

8. A provider whose board is currently paused for client work is skipped and labeled as paused. The action never waits for a paused provider and never retries it in the same activation.

9. When a check finds a board, the visitor sees the company and provider that matched, and the app asks the server to verify and record it. If the provider's check response already contains the job list, the client may upload that response with the result; otherwise the server queues a job refresh. The visitor is told that jobs will appear after indexing completes if indexing is deferred. The action is idempotent: activating it again for the same company does not create duplicate companies, tasks, or jobs.

10. When no board is found, the visitor sees a clear "No board found" result and is not shown an error. A transport error, timeout, CORS failure, or challenge response is reported as "Could not check right now" and is never presented as "not found".

11. On-demand checks use the visitor's own network connection. The action's disclosure says so. The app does not silently proxy the check through the server.

### Background work

12. With background work on, the browser requests small batches of work from the server, performs them one at a time, and reports the outcomes. It does not receive an unbounded list of candidates.

13. Background work covers both kinds of task:
    - **Discovery checks** for company slugs that are queued but not yet checked.
    - **Job refreshes** for companies that are already known and due for a refresh.

14. For providers whose public board endpoint returns the job list together with the company check (Lever, Lever EU, Ashby, Workable), one successful request may satisfy both the discovery and job-refresh task for that company. For Greenhouse, the check and the job fetch are separate requests.

15. Job data fetched by a client is uploaded as the provider's raw response, not as client-normalized rows. The server validates and stages it, and the Go crawler performs the trusted normalization and indexing. Clients never write `indexed_jobs` or `provider_companies` directly.

16. A discovered company is not considered part of the index until the server has re-verified it. A job payload is not considered current until the trusted ingest has accepted it.

17. Background work is capped per browser: at most 300 tasks per session, at most 1,000 tasks per day, and at most 5 discovery tasks or 2 job refreshes in a single batch. Caps reset on the visitor's local day and are visible in the status card.

18. Background work pauses automatically when the tab is hidden for more than a short grace period, when the browser reports the device offline, when the connection is metered or save-data is requested, and when the battery is low and not charging. It resumes when the condition clears and the visitor has not stopped it.

19. The visitor can stop background work at any time. Stopping cancels in-flight requests, returns unused leases, and leaves already-reported results intact. A stopped worker does not restart automatically on the next page load unless the visitor turns it back on.

20. Only one tab per browser performs background work at a time. If several tabs are open, one is the leader and the others remain idle; if the leader closes, another tab may take over.

21. If the browser cannot support the required APIs (for example, no `fetch`, no Web Locks, or a blocked worker), the toggle is unavailable with an explanation rather than failing silently.

22. The status card reports honest counters: tasks attempted, tasks completed, companies found, job payloads uploaded, current provider pauses, and the reason for any pause. It does not claim time saved or coverage that was not observed.

### Politeness and provider policy

23. The client sends at most one provider request at a time and waits at least 1.5 seconds plus random jitter between requests. A per-provider pause always takes precedence over the client's own schedule.

24. A `429` response pauses that provider for all client work, honoring `Retry-After` up to 15 minutes and otherwise pausing for 10 minutes. The client reports the signal and does not retry that provider in the same session until the pause expires.

25. A `403`, `406`, recognized challenge response, `401`, `407`, or `451` stops that provider for client work and is surfaced as a restriction, not as a candidate result. The client never rotates to another network path, proxy, or provider to bypass it.

26. A `404` is a legitimate "not found" result. A `2xx` response with a body that does not match the provider's expected shape is a failed check, not a found company.

27. The client never sends credentials, cookies, authorization headers, or private data to a job-board provider. It uses only the public board endpoints and the request headers a normal browser would send.

28. The server will not hand out work for a provider that is paused, and will not hand out a task that is not in the queue. A client cannot ask the server to fetch an arbitrary URL.

### Trust, verification, and abuse

29. Client reports are hints. The server re-verifies every positive discovery before recording a company, and the trusted ingest validates every staged job payload before indexing it.

30. A client can report only the tasks it was leased or, for on-demand, the variants derived from the company the visitor searched. A report that does not match a lease or a recent on-demand request is rejected.

31. The server rate-limits claims and reports per client token and per hashed network address, and records enough state to throttle or block a client that repeatedly submits false or malformed results. The visitor is not asked to create an account.

32. A small sample of negative discovery results is re-checked by the server. A client whose negatives repeatedly disagree with the server loses trust and is throttled or blocked.

33. Client tokens are short-lived and bound to the browser session. Tokens are not placed in URLs, logs, or analytics.

34. The server stores only the minimum client metadata needed for rate limiting and abuse handling: a token identifier, a hashed address, counters, and timestamps. Raw addresses are not retained in client-work records.

### Data freshness and deduplication

35. A staged job payload is accepted only if it was fetched recently (within 15 minutes by default). A stale payload is discarded in favor of a fresh fetch; it never overwrites newer indexed data.

36. At most one accepted payload per company is used for a refresh window. A newer accepted payload replaces an older staged one; duplicates are collapsed.

37. A company is due for a job refresh when it has no accepted payload or its last successful refresh is older than the configured cadence (6 hours by default). The server decides due-ness; clients do not.

38. Companies discovered by clients are deduplicated against companies already known for that provider. A company removed by the operator is not resurrected by a late client report.

39. A job payload for a company that no longer exists, or that was removed while the task was in flight, is discarded without creating rows.

### Operator controls and observability

40. Seeding is explicit. The operator can enqueue discovery work from a word list or a brute-force range without running the checks locally. Seeding a brute-force range does not materialize the entire range as rows.

41. The operator can enable or disable client work per provider, pause the whole client queue, and purge pending tasks. Existing CLI runs and the local dashboard continue to work unchanged when client work is not configured.

42. The operator can ingest staged client job payloads with a dedicated command, and `--update --jobs` may drain staged payloads before fetching companies that are still due. The choice is explicit and visible in output.

43. Queue depth, recent client activity, provider pauses, and counts of client-discovered companies and ingested payloads are observable from the dashboard or a status command.

44. Ingest is idempotent: running it twice does not duplicate jobs, checkpoints, or bookmarks. A partially ingested payload is either fully applied for that company or not applied at all.

45. The server never returns another client's token, address, or activity to a visitor.

### Failure and edge cases

46. If the client loses connectivity mid-batch, it reports what completed, keeps unreported work out of the completed state, and lets the lease expire so the work can be retried.

47. If a lease expires while a client is still working, a late report is rejected or merged only when it still matches the current lease. The task is not lost.

48. If two clients complete the same task, both reports are accepted idempotently; the database records one outcome and one set of rows.

49. If the visitor navigates away, closes the tab, or the browser suspends the worker, in-flight requests are abandoned, leases expire, and no result is assumed.

50. If the server is unavailable, the client backs off exponentially and stops after a bounded number of consecutive failures. It does not spin.

51. If a provider changes its CORS policy, response shape, or endpoint, the client fails closed for that provider: it reports a failed check, the server pauses the provider if the failure is a restriction signal, and no company is recorded from the bad response.

52. If the visitor's clock is wrong, leases, caps, and cooldowns still behave correctly because the server supplies lease deadlines and the client uses relative timers.

53. On-demand and background work can run at the same time. They share the same per-provider pause state and the same caps, and they never issue concurrent requests from the same browser.

54. Enabling background work while the device is offline, on a metered connection, or on low battery leaves the toggle on but the worker paused, with the reason shown.

### Invariants

55. Only trusted server-side code (the web app's route handlers and the Go crawler) writes company and job data. Clients submit observations only.

56. Background work is opt-in and off by default; stopping it is immediate and persistent for that browser.

57. No client request is used to bypass a rate limit, access control, or provider restriction.

58. No credentials, cookies, or private data leave the browser for a provider.

59. A positive discovery is not recorded until the server verifies it, and a job payload is not indexed until the trusted ingest validates it.

60. Existing CLI flags, discovery ordering, checkpoints, proxy behavior, and dashboard reads continue to work unchanged when client work is not enabled.
