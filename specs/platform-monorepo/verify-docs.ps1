[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSCommandPath
$required = @(
	'ARCHITECTURE.md',
	'CAPABILITY_MAP.md',
	'DATA_MODEL.md',
	'DECISIONS.md',
	'IMPLEMENTATION_PLAN.md',
	'INTERFACES.md',
	'MIGRATION.md',
	'OPERATIONS.md',
	'PROVIDER_POLICY.md',
	'RESEARCH.md',
	'STATE_MODEL.md',
	'STATECHART.md',
	'contracts/public-api.v1.schema.json',
	'contracts/admin/v1/admin.proto',
	'contracts/runner/v1/runner.proto',
	'models/lease-safety/LeaseSafety.tla',
	'models/lease-safety/LeaseSafety.cfg',
	'models/lease-safety/TLC-output.txt',
	'models/lease-safety/view.mjs'
)

$missing = $required | Where-Object { -not (Test-Path (Join-Path $root $_)) }
if ($missing) {
	throw "Missing required platform artifact(s): $($missing -join ', ')"
}

$files = Get-ChildItem -LiteralPath $root -Filter '*.md' -File
foreach ($file in $files) {
	$text = Get-Content -LiteralPath $file.FullName -Raw
	if ($text -notmatch '(?m)^# ') {
		throw "$($file.Name) has no level-one heading."
	}

	$fences = ([regex]::Matches($text, '(?m)^```')).Count
	if ($fences % 2 -ne 0) {
		throw "$($file.Name) has an unclosed fenced code block."
	}

	foreach ($link in [regex]::Matches($text, '\]\(([^)#]+)(?:#[^)]+)?\)')) {
		$target = $link.Groups[1].Value
		if ($target -notmatch '^(?:https?://|mailto:)') {
			$resolved = Join-Path $root $target
			if (-not (Test-Path -LiteralPath $resolved)) {
				throw "$($file.Name) links to missing artifact $target."
			}
		}
	}
}

$architecture = Get-Content -LiteralPath (Join-Path $root 'ARCHITECTURE.md') -Raw
$requiredArchitectureTerms = @(
	'Vercel',
	'Auth0',
	'Cloud Run',
	'Turso',
	'Upstash Redis',
	'Cloudflare R2',
	'GHCR',
	'Windows',
	'Android'
)
$absent = $requiredArchitectureTerms | Where-Object { $architecture -notmatch [regex]::Escape($_) }
if ($absent) {
	throw "ARCHITECTURE.md is missing accepted stack term(s): $($absent -join ', ')"
}

$interfaces = Get-Content -LiteralPath (Join-Path $root 'INTERFACES.md') -Raw
if ($interfaces -match 'TURSO_AUTH_TOKEN|TURSO_DATABASE_URL') {
	throw 'INTERFACES.md must not expose Turso credential names to a public or runner contract.'
}

$openApi = Get-Content -LiteralPath (Join-Path $root 'contracts/public-api.v1.schema.json') -Raw | ConvertFrom-Json
if ($openApi.openapi -ne '3.0.3') {
	throw 'The public contract must be an OpenAPI 3.0.3 document.'
}
if ($null -ne $openApi.security -and $openApi.security.Count -ne 0) {
	throw 'The anonymous public contract must not require authentication.'
}

$tlc = Get-Content -LiteralPath (Join-Path $root 'models/lease-safety/TLC-output.txt') -Raw
if ($tlc -notmatch 'Model checking completed\. No error has been found\.' -or
	$tlc -notmatch '70 states generated, 19 distinct states found, 0 states left on queue\.' -or
	$tlc -notmatch 'The depth of the complete state graph search is 6\.') {
	throw 'TLC-output.txt is missing the documented successful result.'
}

if ($env:PROTOC) {
	& $env:PROTOC "--proto_path=$root" --descriptor_set_out="$env:TEMP\platform-runner-v1.pb" (Join-Path $root 'contracts/runner/v1/runner.proto')
	if ($LASTEXITCODE -ne 0) { throw 'runner.proto compilation failed.' }
	& $env:PROTOC "--proto_path=$root" --descriptor_set_out="$env:TEMP\platform-admin-v1.pb" (Join-Path $root 'contracts/admin/v1/admin.proto')
	if ($LASTEXITCODE -ne 0) { throw 'admin.proto compilation failed.' }
}

Write-Output "Platform verification passed for $($files.Count) Markdown files and all required contract/model artifacts."
