# skillbook: download the one binary for this machine and let it install the skills.
#
#   irm https://raw.githubusercontent.com/osrbck/skillbook/main/install.ps1 | iex
#
# With nothing named, every skill is installed for the agents this machine has. To name skills
# or agents (--claude --codex --agy --kiro --all), pass them to the script:
#
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/osrbck/skillbook/main/install.ps1))) gitcommit --all
#
#   $env:SKILLBOOK_VERSION = 'v1.2.3'    install this release instead of the latest
#   $env:SKILLBOOK_HOME = 'D:\tools\sb'  keep the binary there instead of ~\.skillbook
#
# Windows, x86-64 and arm64. Windows PowerShell 5.1 or PowerShell 7; nothing else is needed.

& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'   # the progress bar makes Windows PowerShell downloads very slow
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $repo = 'osrbck/skillbook'
    $machine = @($env:PROCESSOR_ARCHITEW6432, $env:PROCESSOR_ARCHITECTURE) | Where-Object { $_ } | Select-Object -First 1
    switch ($machine) {
        'ARM64' { $arch = 'arm64' }
        'AMD64' { $arch = 'amd64' }
        default { throw "skillbook: no build for $machine. See https://github.com/$repo/releases" }
    }

    $asset = "skillbook-windows-$arch.exe"
    if ($env:SKILLBOOK_VERSION) {
        $base = "https://github.com/$repo/releases/download/$($env:SKILLBOOK_VERSION)"
    } else {
        $base = "https://github.com/$repo/releases/latest/download"
    }

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("skillbook-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $exe = Join-Path $tmp 'skillbook.exe'
        Write-Host "Downloading $asset ..."
        Invoke-WebRequest -UseBasicParsing -Uri "$base/$asset" -OutFile $exe

        $sums = Join-Path $tmp 'SHA256SUMS'
        $haveSums = $true
        try { Invoke-WebRequest -UseBasicParsing -Uri "$base/SHA256SUMS" -OutFile $sums } catch { $haveSums = $false }
        if ($haveSums) {
            $want = ''
            foreach ($line in Get-Content $sums) {
                $parts = $line.Trim() -split '\s+'
                if ($parts.Count -ge 2 -and $parts[1].TrimStart('*') -eq $asset) { $want = $parts[0] }
            }
            $got = (Get-FileHash -Algorithm SHA256 -Path $exe).Hash.ToLower()
            if ($want -ne $got) { throw 'skillbook: the download does not match its checksum; nothing was installed' }
        } else {
            Write-Host '  (this release has no checksum file: the download was not verified)'
        }

        # `install` copies the binary to its own folder first, so this temporary one can go
        & $exe install @args
        if ($LASTEXITCODE -ne 0) { throw "skillbook: install failed (exit $LASTEXITCODE)" }
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
} @args
