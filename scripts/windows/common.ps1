function Get-HostArch {
    if ($env:OS -ne 'Windows_NT') { throw 'Windows is required.' }
    $arch = $env:PROCESSOR_ARCHITEW6432
    if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
    switch ($arch) {
        'AMD64' { return 'amd64' }
        'ARM64' { return 'arm64' }
        default { throw "Unsupported architecture: $arch" }
    }
}
function Test-GoVersion {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) { return $false }
    $old = $env:GOTOOLCHAIN
    try {
        $env:GOTOOLCHAIN = 'local'
        $version = & go version 2>$null
        if ($LASTEXITCODE -ne 0 -or "$version" -notmatch '^go version go(\d+)\.(\d+)') { return $false }
        return ([int]$Matches[1] -gt 1 -or ([int]$Matches[1] -eq 1 -and [int]$Matches[2] -ge 22))
    } finally { $env:GOTOOLCHAIN = $old }
}
function Assert-GoVersion {
    if (-not (Test-GoVersion)) { throw 'Go 1.22 or newer required; install Go manually or update PATH and start a new shell.' }
}
