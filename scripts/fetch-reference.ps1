# Downloads official latest WordPress core and POC reference themes/plugins into ./reference/
# Safe to re-run; skips already extracted targets unless -Force is passed.
param(
    [switch]$Force
)

$ErrorActionPreference = "Stop"
$RefRoot = Join-Path $PSScriptRoot "..\reference"
$TmpDir  = Join-Path $RefRoot "_downloads"

New-Item -ItemType Directory -Force -Path $RefRoot, $TmpDir, (Join-Path $RefRoot "themes"), (Join-Path $RefRoot "plugins") | Out-Null

function Fetch-And-Extract {
    param(
        [string]$Name,
        [string]$Url,
        [string]$DestDir,
        [string]$CheckPath
    )
    if (-not $Force -and (Test-Path $CheckPath)) {
        Write-Host "[skip] $Name already exists at $CheckPath"
        return
    }
    $zipPath = Join-Path $TmpDir "$Name.zip"
    Write-Host "[download] $Name from $Url ..."
    Invoke-WebRequest -Uri $Url -OutFile $zipPath -UseBasicParsing
    Write-Host "[extract] $Name -> $DestDir ..."
    Expand-Archive -Path $zipPath -DestinationPath $DestDir -Force
}

# 1. Latest WordPress Core (includes Hello Dolly, Akismet, and latest default block themes)
Fetch-And-Extract -Name "wordpress-latest" `
    -Url "https://wordpress.org/latest.zip" `
    -DestDir $RefRoot `
    -CheckPath (Join-Path $RefRoot "wordpress\wp-includes\version.php")

# 2. Classic POC Theme: Twenty Twenty-One
Fetch-And-Extract -Name "twentytwentyone" `
    -Url "https://downloads.wordpress.org/theme/twentytwentyone.latest-stable.zip" `
    -DestDir (Join-Path $RefRoot "themes") `
    -CheckPath (Join-Path $RefRoot "themes\twentytwentyone\style.css")

# 3. Challenging Plugin #1: Contact Form 7
Fetch-And-Extract -Name "contact-form-7" `
    -Url "https://downloads.wordpress.org/plugin/contact-form-7.latest-stable.zip" `
    -DestDir (Join-Path $RefRoot "plugins") `
    -CheckPath (Join-Path $RefRoot "plugins\contact-form-7\wp-contact-form-7.php")

# 4. Challenging Plugin #2: Advanced Custom Fields (Free)
Fetch-And-Extract -Name "advanced-custom-fields" `
    -Url "https://downloads.wordpress.org/plugin/advanced-custom-fields.latest-stable.zip" `
    -DestDir (Join-Path $RefRoot "plugins") `
    -CheckPath (Join-Path $RefRoot "plugins\advanced-custom-fields\acf.php")

# Print exact versions downloaded
$wpVerLine = Select-String -Path (Join-Path $RefRoot "wordpress\wp-includes\version.php") -Pattern '^\$wp_version\s*=' | Select-Object -First 1
Write-Host ""
Write-Host "=== Reference Assets Ready ==="
Write-Host "WordPress: $($wpVerLine.Line)"
Write-Host "Bundled Themes: $((Get-ChildItem (Join-Path $RefRoot 'wordpress\wp-content\themes') -Directory).Name -join ', ')"
Write-Host "Bundled Plugins: $((Get-ChildItem (Join-Path $RefRoot 'wordpress\wp-content\plugins')).Name -join ', ')"
Write-Host "Extra Themes: $((Get-ChildItem (Join-Path $RefRoot 'themes') -Directory).Name -join ', ')"
Write-Host "Extra Plugins: $((Get-ChildItem (Join-Path $RefRoot 'plugins') -Directory).Name -join ', ')"
