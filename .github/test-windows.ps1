param([Parameter(Mandatory)][string]$Suite)
$ErrorActionPreference = 'Stop'
# Keep suite output available in the job log. Surface just test names and
# aggregate counts in annotations, never server output or test credentials.
node --test --test-reporter=tap --test-concurrency=1 $Suite | Tee-Object -Variable results | ForEach-Object {
  Write-Output $_
  if ($_ -match 'HEARTH_FAILURE ([a-z0-9 -]+)') {
    Write-Output "::error title=Electron check::$($Matches[1])"
  }
  if ($Suite -eq 'web/e2e/update.test.mjs' -and $_ -match '^ok (\d+) - ') {
    Write-Output "::notice title=Update regression::$($Matches[1]) passed"
  }
  if ($_ -match "^\s+(failureType|code): '?([a-zA-Z_0-9]+)") {
    Write-Output "::error title=Windows test diagnostic::$($Matches[1]) $($Matches[2])"
  }
  if ($_ -match 'at TestContext\..+/(\w+\.test\.mjs):(\d+):\d+') {
    Write-Output "::error title=Test location::$($Matches[1]) line $($Matches[2])"
  }
  if ($_ -match '^not ok \d+ - (.+)$') {
    $name = $Matches[1].Replace('%','%25')
    Write-Output "::error title=Windows test failed::$name"
  }
}
if ($LASTEXITCODE -or !($results -match '^# skipped 0$') -or !($results -match '^# pass [1-9]')) {
  throw "Failed, empty or skipped suite $Suite"
}
