# Install clean from GitHub releases on Windows.
#
#   irm https://raw.githubusercontent.com/bograh/clean/main/install.ps1 | iex
#
# Environment variables:
#   CLEAN_VERSION         version to install, e.g. v0.1.1 (default: latest release)
#   CLEAN_INSTALL_DIR     where to put clean.exe (default: %LOCALAPPDATA%\Programs\clean)
#   CLEAN_NO_MODIFY_PATH  set to 1 to leave your user PATH unchanged
#
# Works with Windows PowerShell 5.1 and PowerShell 7+.

# Everything runs inside a function so that, when piped into iex, an error
# stops the installer without closing the user's shell.
function Install-Clean {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads very slow on 5.1

    $repo = 'bograh/clean'
    $binary = 'clean.exe'
    $installDir = if ($env:CLEAN_INSTALL_DIR) { $env:CLEAN_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\clean' }
    $version = $env:CLEAN_VERSION

    # GitHub requires TLS 1.2, which Windows PowerShell 5.1 may not enable by default.
    if ($PSVersionTable.PSVersion.Major -lt 6) {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    }

    # --- detect architecture -------------------------------------------------
    # OSArchitecture reports the real CPU even from an emulated x64 process on ARM.
    $arch = $null
    try {
        $arch = [string][System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture
    } catch {}
    if (-not $arch) {
        $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    }
    switch -Regex ($arch) {
        '^(X64|AMD64)$' { $arch = 'amd64' }
        '^ARM64$' { $arch = 'arm64' }
        default { throw "unsupported architecture: $arch" }
    }

    # --- resolve version -----------------------------------------------------
    if (-not $version) {
        try {
            $release = Invoke-RestMethod -UseBasicParsing -Uri "https://api.github.com/repos/$repo/releases/latest" -Headers @{ 'User-Agent' = 'clean-installer' }
        } catch {
            throw "could not find the latest release of ${repo}: $($_.Exception.Message)"
        }
        $version = $release.tag_name
    }
    if (-not $version.StartsWith('v')) { $version = "v$version" }
    $num = $version.Substring(1)

    $archive = "clean_${num}_windows_${arch}.zip"
    $base = "https://github.com/$repo/releases/download/$version"

    # --- download & verify ---------------------------------------------------
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("clean-install-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Write-Host "Downloading clean $version for windows/$arch..."
        $zip = Join-Path $tmp $archive
        try {
            Invoke-WebRequest -UseBasicParsing -Uri "$base/$archive" -OutFile $zip
        } catch {
            throw "download failed: $base/$archive (does version $version exist?)"
        }
        $sums = Join-Path $tmp 'checksums.txt'
        try {
            Invoke-WebRequest -UseBasicParsing -Uri "$base/checksums.txt" -OutFile $sums
        } catch {
            throw "could not download checksums.txt"
        }

        $expected = $null
        foreach ($line in Get-Content $sums) {
            $parts = $line -split '\s+'
            if ($parts.Count -ge 2 -and $parts[1] -eq $archive) { $expected = $parts[0] }
        }
        if (-not $expected) { throw "$archive not listed in checksums.txt" }
        $actual = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash
        if ($actual -ne $expected) { throw "checksum mismatch for $archive" }

        # --- install ---------------------------------------------------------
        Expand-Archive -Path $zip -DestinationPath $tmp -Force
        New-Item -ItemType Directory -Path $installDir -Force | Out-Null
        $target = Join-Path $installDir $binary
        try {
            Copy-Item -Path (Join-Path $tmp $binary) -Destination $target -Force
        } catch {
            throw "could not write $target (is clean running?): $($_.Exception.Message)"
        }
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }

    $installed = & $target --version
    Write-Host "Installed $installed to $target"

    # --- PATH ----------------------------------------------------------------
    # Read the raw registry value: [Environment]::GetEnvironmentVariable would
    # expand entries like %USERPROFILE%\bin, and writing that back would
    # permanently replace them with fixed paths.
    $envKey = 'HKCU:\Environment'
    $userPath = (Get-Item $envKey).GetValue('Path', '', 'DoNotExpandEnvironmentNames')
    $want = $installDir.TrimEnd('\')
    foreach ($entry in ($userPath -split ';')) {
        if ($entry -and [Environment]::ExpandEnvironmentVariables($entry).TrimEnd('\') -eq $want) { return }
    }

    if ($env:CLEAN_NO_MODIFY_PATH -eq '1') {
        Write-Host ""
        Write-Host "$installDir is not on your PATH. Add it to run clean from anywhere."
        return
    }
    $newPath = if ($userPath) { $userPath.TrimEnd(';') + ";$installDir" } else { $installDir }
    Set-ItemProperty -Path $envKey -Name Path -Value $newPath -Type ExpandString
    # Writing the registry directly doesn't tell running programs that the
    # environment changed; setting and clearing a variable through .NET
    # broadcasts WM_SETTINGCHANGE so new terminals see the new PATH.
    [Environment]::SetEnvironmentVariable('CLEAN_INSTALLER_REFRESH', '1', 'User')
    [Environment]::SetEnvironmentVariable('CLEAN_INSTALLER_REFRESH', $null, 'User')
    $env:Path = "$env:Path;$installDir"
    Write-Host ""
    Write-Host "Added $installDir to your user PATH. Restart other terminals to pick it up."
}

Install-Clean
