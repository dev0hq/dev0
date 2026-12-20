<#
.SYNOPSIS
  Read-only preflight checks for dev0 PR reviews inside an isolated detached worktree.

.DESCRIPTION
  Never modifies the user's current branch, working tree, or index.
  Run with -PrNumber <N> to fetch refs/pull/<N>/head, or -Ref HEAD for a dry run.
  Pass -KeepWorktree to retain the detached worktree for Phase 3 ripgrep searches;
  remove it afterward with: git worktree remove "<path>"
#>
[CmdletBinding()]
param(
  [int]$PrNumber = 0,
  [string]$Ref = '',
  [string]$BaseRef = 'origin/main',
  [string]$PrTitle = '',
  [string]$BranchName = '',
  [string]$TargetBranch = 'main',
  [string]$PrBody = '',
  [switch]$KeepWorktree,
  [switch]$SkipArchTests,
  [switch]$SkipBindingsCheck
)

$ErrorActionPreference = 'Continue'

function Invoke-Git {
  param([string[]]$GitArgs, [string]$WorkDir = '')
  if ($WorkDir) {
    $out = & git -C $WorkDir @GitArgs
  } else {
    $out = & git @GitArgs
  }
  return [pscustomobject]@{
    ExitCode = $LASTEXITCODE
    Output   = @($out)
  }
}

function Normalize-RelPath([string]$p) {
  return ($p -replace '\\', '/').TrimStart('./')
}

$repoRootRes = Invoke-Git -GitArgs @('rev-parse', '--show-toplevel')
if ($repoRootRes.ExitCode -ne 0 -or -not $repoRootRes.Output) {
  Write-Error 'Not inside a Git repository.'
  exit 2
}
$repoRoot = ($repoRootRes.Output | Select-Object -First 1).Trim()

$headSpec = ''
$tag = 'ref'
if ($PrNumber -gt 0) {
  $tag = "pr-$PrNumber"
  $remoteRef = "refs/remotes/origin/pr-$PrNumber"
  Write-Output "[preflight] Fetching PR #$PrNumber..."
  $fetchRes = Invoke-Git -GitArgs @('fetch', 'origin', "pull/$PrNumber/head:$remoteRef") -WorkDir $repoRoot
  if ($fetchRes.ExitCode -ne 0) {
    Write-Error "Failed to fetch pull/$PrNumber/head (exit $($fetchRes.ExitCode))."
    exit 2
  }
  $headSpec = $remoteRef
} elseif ($Ref) {
  $headSpec = $Ref
  $tag = ($Ref -replace '[^A-Za-z0-9._-]', '-')
} else {
  Write-Error 'Provide either -PrNumber <N> or -Ref <git-ref>.'
  exit 2
}

$baseCheck = Invoke-Git -GitArgs @('rev-parse', '--verify', $BaseRef) -WorkDir $repoRoot
if ($baseCheck.ExitCode -ne 0) {
  Write-Error "Base ref '$BaseRef' not found. Run: git fetch origin main"
  exit 2
}
$baseSha = ($baseCheck.Output | Select-Object -First 1).Trim()

$headCheck = Invoke-Git -GitArgs @('rev-parse', '--verify', $headSpec) -WorkDir $repoRoot
if ($headCheck.ExitCode -ne 0) {
  Write-Error "Head ref '$headSpec' not found."
  exit 2
}
$headSha = ($headCheck.Output | Select-Object -First 1).Trim()

$wt = Join-Path $env:TEMP "dev0-pr-review-$tag"
if (Test-Path $wt) {
  Write-Output "[preflight] Removing stale worktree at $wt..."
  $null = Invoke-Git -GitArgs @('worktree', 'remove', '--force', $wt) -WorkDir $repoRoot
  if (Test-Path $wt) {
    Remove-Item -Recurse -Force $wt -ErrorAction SilentlyContinue
  }
}

$addRes = Invoke-Git -GitArgs @('worktree', 'add', '--detach', $wt, $headSha) -WorkDir $repoRoot
if ($addRes.ExitCode -ne 0) {
  Write-Error "Failed to create detached worktree at $wt (exit $($addRes.ExitCode))."
  exit 2
}

$bindingsTmp = ''
try {
  $findings = New-Object System.Collections.Generic.List[string]

  Write-Output "=== dev0 PR Preflight ==="
  Write-Output "Base: $BaseRef ($($baseSha.Substring(0, [Math]::Min(10, $baseSha.Length))))"
  Write-Output "Head: $headSpec ($($headSha.Substring(0, [Math]::Min(10, $headSha.Length))))"
  Write-Output "Worktree: $wt"

  # 1. Branch, target branch, PR title & PR body hygiene
  if (-not $BranchName -and $Ref -eq 'HEAD') {
    $detectedBranch = Invoke-Git -GitArgs @('rev-parse', '--abbrev-ref', 'HEAD') -WorkDir $repoRoot
    if ($detectedBranch.ExitCode -eq 0 -and $detectedBranch.Output) {
      $bVal = ($detectedBranch.Output | Select-Object -First 1).Trim()
      if ($bVal -and $bVal -ne 'HEAD') { $BranchName = $bVal }
    }
  }
  if ($TargetBranch -and $TargetBranch -ne 'main') {
    Write-Output "Target branch: '$TargetBranch' (expected 'main')"
    $findings.Add("[warning] target-branch: PR targets '$TargetBranch' instead of 'main' (ci.yml and pr-hygiene.yml only trigger on main)")
  }
  if ($BranchName) {
    $branchOk = $BranchName -cmatch '^(feat|fix|docs|refactor|chore|test|perf|ci)/[a-z0-9._-]+$'
    if ($BranchName -eq 'main') {
      Write-Output "Branch '$BranchName': INVALID (PR head must not be main)"
      $findings.Add("[warning] branch-name: PR head branch is 'main' — open PRs from a <type>/<slug> branch")
    } else {
      Write-Output "Branch '$BranchName': $(if ($branchOk) { 'OK' } else { 'INVALID' })"
      if (-not $branchOk) {
        $reason = "does not match ^(feat|fix|docs|refactor|chore|test|perf|ci)/[a-z0-9._-]+$"
        if ($BranchName -cmatch '^(build|revert)/') {
          $reason = "'build/' and 'revert/' are valid commit types but not allowed branch prefixes in lefthook.yml"
        } elseif ($BranchName -cmatch '[A-Z]') {
          $reason = "branch name contains uppercase characters ($reason)"
        }
        $findings.Add("[warning] branch-name: '$BranchName' — $reason")
      } else {
        $slug = ($BranchName -split '/', 2)[1]
        if ($slug.Length -gt 60) {
          $findings.Add("[nit] branch-name: slug '$slug' is $($slug.Length) chars (prefer <= 60)")
        }
        if ($slug.EndsWith('.') -or $slug.Contains('..')) {
          $findings.Add("[nit] branch-name: slug '$slug' contains trailing '.' or '..'")
        }
      }
    }
  }
  if ($PrTitle) {
    $ccRe = '^(feat|fix|docs|refactor|chore|test|perf|build|ci|revert)(\([a-z0-9-]+\))?!?: .{1,72}$'
    $titleOk = $PrTitle -cmatch $ccRe
    Write-Output "PR title: $(if ($titleOk) { 'OK' } else { 'INVALID' })"
    if (-not $titleOk) {
      $findings.Add("[warning] pr-title: '$PrTitle' does not match Conventional Commits (<= 72 char summary; squash-merged as main commit message)")
    } else {
      if ($PrTitle.Length -gt 72) {
        $findings.Add("[nit] pr-title: full PR title is $($PrTitle.Length) chars (prefer <= 72 total)")
      }
      if ($PrTitle.TrimEnd().EndsWith('.')) {
        $findings.Add("[nit] pr-title: avoid trailing period in PR title '$PrTitle'")
      }
      if ($PrTitle -cmatch '^[a-z]+(\([a-z0-9-]+\))?!?:  ') {
        $findings.Add("[nit] pr-title: extra whitespace after colon in PR title")
      }
    }
    if ($PrTitle -match '^\s*(WIP|\[WIP\]|DRAFT)\b') {
      $findings.Add("[warning] pr-title: PR title still marked WIP/DRAFT")
    }
    if ($PrTitle -cmatch '^[a-z]+(\([a-z0-9-]+\))?!:' -and $PrBody -and $PrBody -notmatch 'BREAKING[ -]CHANGE:') {
      $findings.Add("[nit] pr-breaking: PR title uses '!' breaking marker, consider adding a 'BREAKING CHANGE:' note in the PR body")
    }
  }
  if ($PrBody) {
    if ($PrBody -match '<!--\s*(What changed and why\?|Drag and drop light / dark screenshots|e\.g\., Closes #12)') {
      $findings.Add("[nit] pr-body: unfilled HTML template placeholder comments left in PR description")
    }
  }

  # 2. Commit messages, signatures, linear history, trailers & hygiene
  $commitsRes = Invoke-Git -GitArgs @('rev-list', "$baseSha..$headSha") -WorkDir $wt
  $commitShas = @($commitsRes.Output | Where-Object { $_ -and $_.Trim() })
  $unsigned = @()
  $badMsgs = @()
  $merges = @()
  $tempCommits = @()
  $emptyCommits = @()
  $msgNits = @()
  $breakingMismatch = @()
  $badAuthors = @()
  foreach ($sha in $commitShas) {
    $raw = Invoke-Git -GitArgs @('cat-file', 'commit', $sha) -WorkDir $wt
    $shortSha = $sha.Substring(0, [Math]::Min(7, $sha.Length))
    $inHeader = $true
    $hasSig = $false
    $parentCount = 0
    $authorLine = ''
    $bodyLines = New-Object System.Collections.Generic.List[string]
    foreach ($line in $raw.Output) {
      if ($inHeader) {
        if ($line -eq '') { $inHeader = $false; continue }
        if ($line -match '^gpgsig ') { $hasSig = $true }
        elseif ($line -match '^parent ') { $parentCount++ }
        elseif ($line -match '^author ') { $authorLine = $line }
      } else {
        $bodyLines.Add([string]$line)
      }
    }
    $subject = if ($bodyLines.Count -gt 0) { $bodyLines[0] } else { '' }
    $label = "$shortSha $subject"

    if (-not $hasSig) { $unsigned += $label }
    if ($parentCount -gt 1) { $merges += $label }
    if ($authorLine -notmatch '^author .+ <[^>\s]+@[^>\s]+> ') {
      $badAuthors += "$shortSha ($authorLine)"
    }
    if ($subject -match '^(fixup!|squash!|amend!)\s' -or $subject -match '^(WIP|wip)(\b|:)') {
      $tempCommits += $label
      continue
    }
    if ($parentCount -le 1) {
      $dt = Invoke-Git -GitArgs @('diff-tree', '--no-commit-id', '--name-only', '-r', $sha) -WorkDir $wt
      $touchedInCommit = @($dt.Output | Where-Object { $_ -and $_.Trim() })
      if ($touchedInCommit.Count -eq 0) { $emptyCommits += $label }
    }
    if ($subject -notmatch '^(Merge |Revert )' -and
        $subject -cnotmatch '^(feat|fix|docs|refactor|chore|test|perf|build|ci|revert)(\([a-z0-9-]+\))?!?: .{1,72}$') {
      $badMsgs += $label
    } else {
      if ($subject.Length -gt 72) {
        $msgNits += "$shortSha subject is $($subject.Length) chars (prefer <= 72 total)"
      }
      if ($subject.TrimEnd().EndsWith('.')) {
        $msgNits += "$shortSha subject ends with a trailing period"
      }
    }
    if ($bodyLines.Count -ge 2 -and $bodyLines[1].Trim() -ne '') {
      $msgNits += "$shortSha missing blank line between commit subject and body"
    }
    $bodyText = if ($bodyLines.Count -gt 1) { ($bodyLines | Select-Object -Skip 1) -join "`n" } else { '' }
    $hasBang = ($subject -cmatch '^[a-z]+(\([a-z0-9-]+\))?!:')
    $hasBreakingFooter = ($bodyText -cmatch '(?m)^BREAKING[ -]CHANGE:')
    if ($hasBang -and -not $hasBreakingFooter) {
      $breakingMismatch += "$shortSha uses '!' without a 'BREAKING CHANGE:' footer"
    } elseif ($hasBreakingFooter -and -not $hasBang) {
      $breakingMismatch += "$shortSha has 'BREAKING CHANGE:' footer without '!' in subject"
    }
  }
  Write-Output "Commits in range: $($commitShas.Count) (unsigned: $($unsigned.Count), merge: $($merges.Count), temp/WIP: $($tempCommits.Count), non-conventional: $($badMsgs.Count), empty: $($emptyCommits.Count))"
  foreach ($u in $unsigned) { $findings.Add("[warning] unsigned-commit: $u") }
  foreach ($m in $merges) { $findings.Add("[warning] merge-commit: $m (main-protection enforces linear history)") }
  foreach ($t in $tempCommits) { $findings.Add("[warning] temp-commit: $t (squash/reword before merge)") }
  foreach ($a in $badAuthors) { $findings.Add("[warning] commit-author: malformed author header on $a") }
  foreach ($b in $badMsgs) { $findings.Add("[nit] commit-message: $b") }
  foreach ($bm in $breakingMismatch) { $findings.Add("[warning] breaking-change: $bm") }
  foreach ($ec in $emptyCommits) { $findings.Add("[nit] empty-commit: $ec") }
  foreach ($mn in ($msgNits | Select-Object -First 10)) { $findings.Add("[nit] commit-style: $mn") }

  # 3. Changed files, diff triage, docs-only classification
  $filesRes = Invoke-Git -GitArgs @('diff', '--name-only', "$baseSha...$headSha") -WorkDir $wt
  $changedFiles = @($filesRes.Output | Where-Object { $_ -and $_.Trim() } | ForEach-Object { Normalize-RelPath $_ })
  $numstatRes = Invoke-Git -GitArgs @('diff', '--numstat', "$baseSha...$headSha") -WorkDir $wt
  $totalAdd = 0
  $totalDel = 0
  foreach ($row in $numstatRes.Output) {
    $parts = $row -split "`t"
    if ($parts.Count -ge 3) {
      if ($parts[0] -match '^\d+$') { $totalAdd += [int]$parts[0] }
      if ($parts[1] -match '^\d+$') { $totalDel += [int]$parts[1] }
    }
  }
  $docsOnly = ($changedFiles.Count -gt 0)
  foreach ($f in $changedFiles) {
    if ($f -notmatch '^(docs/|.+\.md$|\.github/workflows/pages\.yml$)') {
      $docsOnly = $false
      break
    }
  }
  $isLarge = (($totalAdd + $totalDel) -gt 400)
  Write-Output "Changed files: $($changedFiles.Count) (+$totalAdd / -$totalDel) | docs-only=$docsOnly | large-pr=$isLarge"
  if ($isLarge) {
    Write-Output "TIP: >400 changed lines — split Go, frontend, and cross-file passes across parallel read-only subagents."
  }

  # 4. Tracked generated artifacts check
  $trackedArtifactsRes = Invoke-Git -GitArgs @('ls-files', 'frontend/dist', 'build/bin', 'docs/.vitepress/dist', 'docs/.vitepress/cache', 'node_modules') -WorkDir $wt
  $trackedArtifacts = @($trackedArtifactsRes.Output | Where-Object { $_ -and $_.Trim() })
  if ($trackedArtifacts.Count -gt 0) {
    Write-Output "Tracked generated artifacts: $($trackedArtifacts.Count)"
    foreach ($a in ($trackedArtifacts | Select-Object -First 10)) {
      $findings.Add("[critical] generated-artifact: tracked file '$a'")
    }
  } else {
    Write-Output "Tracked generated artifacts: 0"
  }

  # 4b. Conflict markers, trailing whitespace, junk/env files, large added binaries
  $diffCheckRes = Invoke-Git -GitArgs @('diff', '--check', "$baseSha...$headSha") -WorkDir $wt
  if ($diffCheckRes.ExitCode -ne 0 -and $diffCheckRes.Output.Count -gt 0) {
    $conflictLines = @($diffCheckRes.Output | Where-Object { $_ -match 'leftover conflict marker' })
    $wsLines = @($diffCheckRes.Output | Where-Object { $_ -match 'trailing whitespace|space before tab' })
    foreach ($cl in ($conflictLines | Select-Object -First 10)) {
      $findings.Add("[critical] conflict-marker: $cl")
    }
    if ($wsLines.Count -gt 0) {
      Write-Output "Whitespace warnings (git diff --check): $($wsLines.Count)"
      $findings.Add("[nit] whitespace: $($wsLines.Count) line(s) with trailing whitespace or space-before-tab")
    }
  }
  $addedRes = Invoke-Git -GitArgs @('diff', '--diff-filter=A', '--name-only', "$baseSha...$headSha") -WorkDir $wt
  $addedFiles = @($addedRes.Output | Where-Object { $_ -and $_.Trim() } | ForEach-Object { Normalize-RelPath $_ })
  foreach ($af in $addedFiles) {
    $leaf = Split-Path $af -Leaf
    if ($leaf -match '^\.env($|\.)' -and $leaf -notmatch '\.(example|sample|template)$') {
      $findings.Add("[critical] env-file: newly added '$af' may contain secrets")
    } elseif ($af -match '(^|/)(Thumbs\.db|\.DS_Store)$|\.bak$|\.tmp$|^\.impeccable/') {
      $findings.Add("[warning] stray-file: '$af' looks like a temporary/local artifact")
    }
    $szRes = Invoke-Git -GitArgs @('cat-file', '-s', "${headSha}:$af") -WorkDir $wt
    if ($szRes.ExitCode -eq 0 -and $szRes.Output -and ($szRes.Output[0] -match '^\d+$')) {
      $szBytes = [int64]$szRes.Output[0]
      if ($szBytes -gt 1048576) {
        $mb = [Math]::Round($szBytes / 1048576.0, 2)
        $findings.Add("[warning] large-file: newly added '$af' is $mb MiB (> 1 MiB)")
      }
    }
  }

  # 5. CODEOWNERS sensitive paths touched
  $codeownersPath = Join-Path $wt '.github\CODEOWNERS'
  $ownerPatterns = @()
  if (Test-Path $codeownersPath) {
    foreach ($line in Get-Content $codeownersPath) {
      $t = $line.Trim()
      if (-not $t -or $t.StartsWith('#')) { continue }
      $pat = ($t -split '\s+')[0].TrimStart('/')
      if ($pat) { $ownerPatterns += $pat }
    }
  }
  $touchedSensitive = @()
  foreach ($f in $changedFiles) {
    foreach ($pat in $ownerPatterns) {
      if ($pat.EndsWith('/')) {
        if ($f.StartsWith($pat)) { $touchedSensitive += $f; break }
      } elseif ($f -eq $pat) {
        $touchedSensitive += $f; break
      }
    }
  }
  if ($touchedSensitive.Count -gt 0) {
    Write-Output "CODEOWNERS sensitive paths touched ($($touchedSensitive.Count)): $($touchedSensitive -join ', ')"
  }

  # 6. Version bump files check
  $versionFiles = @(
    'internal/app/app.go',
    'frontend/src/lib/version.ts',
    'build/windows/info.json',
    'build/windows/wails.exe.manifest',
    'build/windows/installer/dev0.nsi'
  )
  $touchedVersion = @($changedFiles | Where-Object { $versionFiles -contains $_ })
  if ($touchedVersion.Count -gt 0) {
    $hasChangelog = ($changedFiles -contains 'CHANGELOG.md')
    Write-Output "Version files touched ($($touchedVersion.Count)/5, CHANGELOG=$hasChangelog): $($touchedVersion -join ', ')"
    if ($touchedVersion.Count -lt 5 -or -not $hasChangelog) {
      $findings.Add("[warning] version-bump: partial version bump ($($touchedVersion.Count)/5 files, CHANGELOG=$hasChangelog) — feature PRs should not bump versions; release PRs must update all 5 + CHANGELOG.md")
    }
  }

  # 7. Dependency edits -> flag govulncheck / npm audit (skipped by ci.yml)
  $depFiles = @($changedFiles | Where-Object {
    $_ -in @('go.mod', 'go.sum', 'frontend/package.json', 'frontend/package-lock.json', 'docs/package.json', 'docs/package-lock.json')
  })
  if ($depFiles.Count -gt 0) {
    Write-Output "Dependency files touched (run govulncheck / npm audit manually — release.yml only): $($depFiles -join ', ')"
  }

  # 8. Go API / bindings-relevant files check
  $changedGo = @($changedFiles | Where-Object { $_ -match '\.go$' -and (Test-Path (Join-Path $wt $_)) })
  $changedBindings = @($changedFiles | Where-Object { $_ -match '^frontend/bindings/' })
  $apiTouches = @($changedFiles | Where-Object {
    $_ -match '^internal/app/(mod_.*\.go|shell_api\.go|app\.go)$' -or
    $_ -match '^internal/(config|store|phpmgr|importer|db|redisx|ssh|vhosts|services|mailpit|githost|httpclient|share)/.*\.go$'
  } | Where-Object { $_ -notmatch '_test\.go$' })

  if ($changedGo.Count -gt 0 -and (Get-Command gofmt -ErrorAction SilentlyContinue)) {
    $goAbs = $changedGo | ForEach-Object { Join-Path $wt $_ }
    $unformatted = @(& gofmt -l @goAbs | Where-Object { $_ })
    if ($unformatted.Count -gt 0) {
      Write-Output "gofmt unformatted files: $($unformatted.Count)"
      foreach ($uf in $unformatted) {
        $rel = Normalize-RelPath ($uf.Replace($wt, '').TrimStart('\', '/'))
        $findings.Add("[warning] gofmt: '$rel' is not formatted with gofmt")
      }
    } else {
      Write-Output "gofmt: OK ($($changedGo.Count) changed Go files)"
    }
  }

  # 9. Architecture tests in detached worktree
  $shouldRunArch = (-not $SkipArchTests) -and (Get-Command go -ErrorAction SilentlyContinue) -and (
    @($changedFiles | Where-Object { $_ -match '\.go$|^frontend/src/' }).Count -gt 0
  )
  if ($shouldRunArch) {
    Write-Output "[preflight] Running TestArch* in detached worktree..."
    Push-Location $wt
    try {
      $archOut = & go test -run '^TestArch' ./internal/app
      $archCode = $LASTEXITCODE
    } finally {
      Pop-Location
    }
    if ($archCode -ne 0) {
      Write-Output "TestArch*: FAILED"
      foreach ($line in ($archOut | Select-String 'FAIL|Error|arch_test' | Select-Object -First 15)) {
        $findings.Add("[warning] arch-test: $($line.ToString().Trim())")
      }
    } else {
      Write-Output "TestArch*: OK"
    }
  }

  # 10. Wails v3 bindings drift check
  $shouldCheckBindings = (-not $SkipBindingsCheck) -and $apiTouches.Count -gt 0 -and (Get-Command wails3 -ErrorAction SilentlyContinue)
  if ($shouldCheckBindings) {
    Write-Output "[preflight] Checking Wails v3 bindings drift..."
    $bindingsTmp = Join-Path $env:TEMP "dev0-bindings-check-$tag"
    if (Test-Path $bindingsTmp) { Remove-Item -Recurse -Force $bindingsTmp }
    New-Item -ItemType Directory -Force -Path $bindingsTmp | Out-Null
    Push-Location $wt
    try {
      $null = & wails3 generate bindings -ts -d $bindingsTmp
      $genCode = $LASTEXITCODE
    } finally {
      Pop-Location
    }
    if ($genCode -ne 0) {
      Write-Output "Bindings check: FAILED (wails3 exit $genCode)"
    } else {
      $repoBindDir = Join-Path $wt 'frontend\bindings'
      $genFiles = @{}
      Get-ChildItem -Path $bindingsTmp -Recurse -File | ForEach-Object {
        $rel = Normalize-RelPath ($_.FullName.Substring($bindingsTmp.Length).TrimStart('\', '/'))
        $genFiles[$rel] = (Get-FileHash $_.FullName -Algorithm SHA256).Hash
      }
      $repoFiles = @{}
      if (Test-Path $repoBindDir) {
        Get-ChildItem -Path $repoBindDir -Recurse -File | ForEach-Object {
          $rel = Normalize-RelPath ($_.FullName.Substring($repoBindDir.Length).TrimStart('\', '/'))
          $repoFiles[$rel] = (Get-FileHash $_.FullName -Algorithm SHA256).Hash
        }
      }
      $drift = @()
      foreach ($k in $genFiles.Keys) {
        if (-not $repoFiles.ContainsKey($k)) { $drift += "missing: $k" }
        elseif ($repoFiles[$k] -ne $genFiles[$k]) { $drift += "modified: $k" }
      }
      foreach ($k in $repoFiles.Keys) {
        if (-not $genFiles.ContainsKey($k)) { $drift += "extra: $k" }
      }
      if ($drift.Count -gt 0) {
        Write-Output "Bindings drift: $($drift.Count) file(s)"
        foreach ($d in ($drift | Select-Object -First 10)) {
          $findings.Add("[warning] bindings-drift: $d")
        }
      } else {
        Write-Output "Bindings drift: OK (0 diffs)"
      }
    }
  } elseif ($apiTouches.Count -gt 0 -and $changedBindings.Count -eq 0) {
    Write-Output "Bindings check: skipped (wails3 missing or -SkipBindingsCheck) — manually check if exported API signatures changed."
  }

  # 11. Optional gitleaks scan
  if (Get-Command gitleaks -ErrorAction SilentlyContinue) {
    Write-Output "[preflight] Running gitleaks on $baseSha..$headSha..."
    $glRes = & gitleaks detect --source=$wt --config=(Join-Path $wt '.gitleaks.toml') --redact --no-banner --log-opts="$baseSha..$headSha"
    if ($LASTEXITCODE -ne 0) {
      Write-Output "gitleaks: FINDINGS DETECTED"
      $findings.Add("[critical] gitleaks: potential secret detected in $baseSha..$headSha (inspect locally with --redact)")
    } else {
      Write-Output "gitleaks: OK"
    }
  } else {
    Write-Output "gitleaks: not installed (relies on CI hygiene job)"
  }

  Write-Output ""
  Write-Output "=== Preflight findings ($($findings.Count)) ==="
  if ($findings.Count -eq 0) {
    Write-Output "None."
  } else {
    foreach ($item in $findings) { Write-Output "- $item" }
  }
} finally {
  if ($bindingsTmp -and (Test-Path $bindingsTmp)) {
    Remove-Item -Recurse -Force $bindingsTmp -ErrorAction SilentlyContinue
  }
  if ($KeepWorktree) {
    Write-Output ""
    Write-Output "Worktree kept for Phase 3 search: $wt"
    Write-Output "Cleanup when done: git worktree remove `"$wt`""
  } else {
    $null = Invoke-Git -GitArgs @('worktree', 'remove', '--force', $wt) -WorkDir $repoRoot
  }
}
