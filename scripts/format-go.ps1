param([switch]$Check)
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path $PSScriptRoot -Parent
$goFiles = Get-ChildItem -LiteralPath (Join-Path $projectRoot 'app'),(Join-Path $projectRoot 'pkg') -Recurse -File -Filter '*.go' | Where-Object {
    $_.Name -notmatch '\.pb\.go$|_gen\.go$' -and
    -not (Select-String -LiteralPath $_.FullName -Pattern '^// Code generated .* DO NOT EDIT\.' -Quiet)
}
$unformatted = @()
foreach ($goFile in $goFiles) {
    if ($Check) {
        $unformatted += & gofmt -s -l $goFile.FullName
    } else {
        & gofmt -s -w $goFile.FullName
    }
    if ($LASTEXITCODE -ne 0) { throw "gofmt failed: $($goFile.FullName)" }
}
if ($unformatted.Count -gt 0) {
    $unformatted | Write-Output
    exit 1
}
Write-Output "Go format check completed: $($goFiles.Count) source files."
