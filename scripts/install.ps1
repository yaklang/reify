# Install a reify release binary on Windows.
#
#   powershell -ExecutionPolicy Bypass -c "irm https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.ps1 | iex"
#
# Environment:
#   REIFY_VERSION       version tag, for example v0.5.0 (default: latest)
#   REIFY_REPO          GitHub owner/repo (default: yaklang/reify)
#   REIFY_INSTALL_DIR   target directory (default: %LOCALAPPDATA%\reify\bin)
#   REIFY_BASE_URL      override the download base (used by tests)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Get-ReifyEnvValue {
	param(
		[string]$Name,
		[string]$Default
	)
	$value = [Environment]::GetEnvironmentVariable($Name)
	if ([string]::IsNullOrWhiteSpace($value)) {
		return $Default
	}
	return $value
}

function Assert-ReifyWindows {
	if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) {
		throw 'Windows is required; use scripts/install.sh on Linux or macOS'
	}
}

function Get-ReifyArchitecture {
	$raw = $env:PROCESSOR_ARCHITEW6432
	if ([string]::IsNullOrWhiteSpace($raw)) {
		$raw = $env:PROCESSOR_ARCHITECTURE
	}
	if ([string]::IsNullOrWhiteSpace($raw)) {
		throw 'cannot determine CPU architecture'
	}
	switch ($raw.Trim().ToUpperInvariant()) {
		'AMD64' { return 'amd64' }
		'ARM64' { return 'arm64' }
		default { throw "unsupported architecture: $raw" }
	}
}

function Get-ReifyTag {
	param([string]$Version)
	if ([string]::IsNullOrWhiteSpace($Version)) {
		throw 'version is empty'
	}
	$trimmed = $Version.Trim()
	if ($trimmed.StartsWith('v')) {
		return $trimmed
	}
	return "v$trimmed"
}

function Get-ReifyLatestVersion {
	param([string]$Repo)
	$uri = "https://api.github.com/repos/$Repo/releases/latest"
	try {
		$response = Invoke-WebRequest -Uri $uri -UseBasicParsing -Headers @{ 'User-Agent' = 'reify-install' }
		$release = $response.Content | ConvertFrom-Json
		$version = [string]$release.tag_name
	} catch {
		throw "cannot resolve the latest release: $($_.Exception.Message); set REIFY_VERSION"
	}
	if ([string]::IsNullOrWhiteSpace($version)) {
		throw 'cannot resolve the latest release; set REIFY_VERSION'
	}
	return $version
}

function Invoke-ReifyDownload {
	param(
		[string]$Uri,
		[string]$OutFile
	)
	# Windows PowerShell 5.1 may default to TLS 1.0 on older systems.
	try {
		[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
	} catch {
	}
	$oldProgress = $ProgressPreference
	$ProgressPreference = 'SilentlyContinue'
	try {
		Invoke-WebRequest -Uri $Uri -OutFile $OutFile -UseBasicParsing
	} catch {
		throw "download failed: $Uri ($($_.Exception.Message))"
	} finally {
		$ProgressPreference = $oldProgress
	}
}

function Get-ReifyChecksum {
	param(
		[string]$SumsFile,
		[string]$AssetName
	)
	foreach ($line in (Get-Content -LiteralPath $SumsFile)) {
		if ($line -match '^\s*([0-9A-Fa-f]{64})\s+\*?(\S+)\s*$') {
			if ($Matches[2] -eq $AssetName) {
				return $Matches[1].ToLowerInvariant()
			}
		}
	}
	return $null
}

function Add-ReifyToUserPath {
	param([string]$Dir)
	if ([string]::IsNullOrWhiteSpace($Dir)) {
		return
	}
	$normalized = $Dir.TrimEnd('\', '/')
	try {
		$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
		$present = $false
		if (-not [string]::IsNullOrWhiteSpace($userPath)) {
			foreach ($entry in ($userPath -split ';')) {
				if ($entry.Trim().TrimEnd('\', '/') -ieq $normalized) {
					$present = $true
					break
				}
			}
		}
		if ($present) {
			Write-Host "$Dir is already on PATH"
		} else {
			if ([string]::IsNullOrWhiteSpace($userPath)) {
				$newPath = $Dir
			} else {
				$newPath = $userPath.TrimEnd(';') + ';' + $Dir
			}
			[Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
			Write-Host "added $Dir to user PATH; open a new terminal to use reify"
		}

		$inProcess = $false
		if (-not [string]::IsNullOrWhiteSpace($env:Path)) {
			foreach ($entry in ($env:Path -split ';')) {
				if ($entry.Trim().TrimEnd('\', '/') -ieq $normalized) {
					$inProcess = $true
					break
				}
			}
		}
		if (-not $inProcess) {
			$env:Path = "$Dir;$env:Path"
		}
	} catch {
		Write-Warning "could not update user PATH automatically: $($_.Exception.Message)"
		Write-Host "add $Dir to PATH manually"
	}
}

function Install-ReifyArchive {
	param(
		[Parameter(Mandatory = $true)][string]$Repo,
		[Parameter(Mandatory = $true)][string]$Version,
		[Parameter(Mandatory = $true)][string]$BaseUrl,
		[Parameter(Mandatory = $true)][string]$Architecture,
		[Parameter(Mandatory = $true)][string]$InstallDir
	)
	if ($Version -eq 'latest') {
		$Version = Get-ReifyLatestVersion -Repo $Repo
	}
	$tag = Get-ReifyTag -Version $Version
	$asset = "reify-windows-$Architecture.zip"
	$base = $BaseUrl.TrimEnd('/')
	$url = "$base/$tag/$asset"
	$sumsUrl = "$base/$tag/sha256sums.txt"

	$tempDir = Join-Path ([IO.Path]::GetTempPath()) ("reify-install-" + [Guid]::NewGuid().ToString('N'))
	New-Item -ItemType Directory -Path $tempDir -Force | Out-Null
	try {
		$archive = Join-Path $tempDir $asset
		$sumsFile = Join-Path $tempDir 'sha256sums.txt'
		Write-Host "downloading $url"
		Invoke-ReifyDownload -Uri $url -OutFile $archive
		Invoke-ReifyDownload -Uri $sumsUrl -OutFile $sumsFile

		$expected = Get-ReifyChecksum -SumsFile $sumsFile -AssetName $asset
		if ([string]::IsNullOrWhiteSpace($expected)) {
			throw "no checksum for $asset in sha256sums.txt"
		}
		$actual = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant()
		if ($actual -ne $expected) {
			throw "checksum mismatch: got $actual want $expected"
		}
		Write-Host "checksum ok: $expected"

		Expand-Archive -LiteralPath $archive -DestinationPath $tempDir -Force
		$binary = Get-ChildItem -LiteralPath $tempDir -Filter 'reify.exe' -File -Recurse | Select-Object -First 1
		if ($null -eq $binary) {
			throw "archive does not contain reify.exe"
		}
		New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
		$target = Join-Path $InstallDir 'reify.exe'
		Copy-Item -LiteralPath $binary.FullName -Destination $target -Force
		return $target
	} finally {
		Remove-Item -LiteralPath $tempDir -Recurse -Force -ErrorAction SilentlyContinue
	}
}

function Invoke-ReifyInstall {
	Assert-ReifyWindows

	$repo = Get-ReifyEnvValue -Name 'REIFY_REPO' -Default 'yaklang/reify'
	$version = Get-ReifyEnvValue -Name 'REIFY_VERSION' -Default 'latest'
	$base = Get-ReifyEnvValue -Name 'REIFY_BASE_URL' -Default "https://github.com/$repo/releases/download"
	$installDir = [Environment]::GetEnvironmentVariable('REIFY_INSTALL_DIR')
	if ([string]::IsNullOrWhiteSpace($installDir)) {
		if ([string]::IsNullOrWhiteSpace($env:LOCALAPPDATA)) {
			throw 'LOCALAPPDATA is not set; set REIFY_INSTALL_DIR'
		}
		$installDir = Join-Path $env:LOCALAPPDATA 'reify\bin'
	}

	$architecture = Get-ReifyArchitecture
	$target = Install-ReifyArchive -Repo $repo -Version $version -BaseUrl $base -Architecture $architecture -InstallDir $installDir
	Write-Host "installed $target"
	& $target version
	if ($LASTEXITCODE -ne 0) {
		throw "installed binary failed to run: $target"
	}
	Add-ReifyToUserPath -Dir $installDir
}

if ($MyInvocation.InvocationName -ne '.') {
	try {
		Invoke-ReifyInstall
	} catch {
		$message = $_.Exception.Message
		if ($message -notlike 'reify install:*') {
			$message = "reify install: $message"
		}
		[Console]::Error.WriteLine($message)
		exit 1
	}
}
