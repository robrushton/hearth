param([Parameter(Mandatory)][string]$Suite)
$ErrorActionPreference = 'Stop'
# Keep suite output available in the job log. Surface just test names and
# aggregate counts in annotations, never server output or test credentials.
node --test --test-reporter=tap --test-concurrency=1 $Suite | Tee-Object -Variable results | ForEach-Object {
  Write-Output $_
  if ($_ -match '^not ok \d+ - (.+)$') {
    $name = $Matches[1].Replace('%','%25')
    Write-Output "::error title=Windows test failed::$name"
  }
}
if ($LASTEXITCODE -or !($results -match '^# skipped 0$') -or !($results -match '^# pass [1-9]')) {
  throw "Failed, empty or skipped suite $Suite"
}
