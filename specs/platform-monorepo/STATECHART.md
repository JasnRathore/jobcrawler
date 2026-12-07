# Lease safety model

This model checks the offer, device, lease, and provider safety rules in `STATE_MODEL.md`. It is not a replacement for implementation tests. It proves the stated rules in a bounded model with two device owners (a, b) where only the offer owner can activate the lease.

## Rules checked

1. A blocked device never has an active lease.
2. A stopped provider never has an active lease.
3. Once a lease becomes terminal, it remains terminal forever.
4. An active lease's owner is always the device that received its offer.
5. Every state uses one declared device, lease, provider, offer-owner, and owner value.

`InvalidAcceptByA` and `InvalidAcceptByB` model a non-owner attempting acceptance. The control-plane rejection leaves every variable unchanged. Only `AcceptByA` or `AcceptByB` can activate an offer, and each requires the matching offer owner.

## Result

TLC 1.7.4 (TLC2 2.19, revision `5a47802`) completed the full state graph with Java 17: 19 distinct states, 70 states generated, search depth 6, and no errors. All four invariants and the terminal temporal property hold. The checked sources are [`LeaseSafety.tla`](models/lease-safety/LeaseSafety.tla), [`LeaseSafety.cfg`](models/lease-safety/LeaseSafety.cfg), and the optional reader view [`view.mjs`](models/lease-safety/view.mjs). The complete tool output is committed as [`TLC-output.txt`](models/lease-safety/TLC-output.txt).

```mermaid
stateDiagram-v2
  [*] --> Pending
  Pending --> Offered: scheduler offers work to a or b
  Offered --> Active: matching owner accepts
  Offered --> Pending: offer expires
  Offered --> Cancelled: device or provider becomes ineligible
  Active --> Pending: lease expires
  Active --> Terminal: runner completes work
  Active --> Cancelled: device or provider becomes ineligible
  Cancelled --> Pending: device restored or provider resumed
  Terminal --> Terminal: terminal is absorbing
```

The diagram is a reader view of lease states; device and provider eligibility guards are defined in the TLA+ actions. It does not show stuttering rejection steps.

## Reproduce with TLC directly

Download `tla2tools.jar` from the TLA+ 1.7.4 release and require SHA-256 `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`. No statechart script is needed for model checking.

```powershell
$jarUrl = "https://github.com/tlaplus/tlaplus/releases/download/v1.7.4/tla2tools.jar"
$jarPath = "$env:TEMP\platform-tla2tools.jar"
if (-not (Test-Path $jarPath)) { Invoke-WebRequest -Uri $jarUrl -OutFile $jarPath }
$actualHash = (Get-FileHash $jarPath -Algorithm SHA256).Hash.ToLower()
$expectedHash = "936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88"
if ($actualHash -ne $expectedHash) { throw "TLA+ jar hash mismatch: $actualHash" }

Set-Location "specs\platform-monorepo\models\lease-safety"
$scratch = "$env:TEMP\platform-tlc-scratch"
New-Item -ItemType Directory -Force -Path $scratch | Out-Null
java "-Djava.io.tmpdir=$scratch" -cp $jarPath tlc2.TLC `
  -tool -workers 1 -fp 0 -lncheck final -deadlock `
  -config LeaseSafety.cfg LeaseSafety.tla
```

Expected terminal output: `Model checking completed. No error has been found.` followed by `70 states generated, 19 distinct states found, 0 states left on queue.` and `The depth of the complete state graph search is 6.`

The optional chart wrapper is only a visualization aid. `TLC-output.txt` is the authoritative evidence for the model-checking claim.
