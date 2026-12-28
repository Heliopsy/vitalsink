New-Item -ItemType Directory -Force "$env:LOCALAPPDATA\vitalsink" | Out-Null
@'
# Sends values to vitalsink. It reads lines such as: weight 71.4 kg
#   send.ps1 pair   asks for the code and stores the token
#   send.ps1 run    sends what measure.ps1 in the same folder prints
param([string]$Command)
$ErrorActionPreference = 'Stop'
$server = 'https://vitalsink.example'
$source = 'My script' # the name of this data in vitalsink
$tokenFile = Join-Path $PSScriptRoot 'token.txt'

function Send($path, $headers, $content) {
    $body = [Text.Encoding]::UTF8.GetBytes((ConvertTo-Json $content -Depth 5))
    try {
        Invoke-RestMethod -Method Post -Uri "$server$path" -Headers $headers -Body $body -ContentType 'application/json'
    } catch {
        if ($_.ErrorDetails) { throw "Refused: $($_.ErrorDetails.Message)" }
        throw
    }
}

if ($Command -eq 'pair') {
    $code = Read-Host 'Code'
    $answer = Send '/v1/generic/pair' @{} @{ code = $code.Trim() }
    # Windows encrypts it so that only your account on this computer can read it.
    ConvertTo-SecureString $answer.token -AsPlainText -Force | ConvertFrom-SecureString | Set-Content $tokenFile
    'Paired.'
    exit
}

if ($Command -eq 'run') { $lines = & (Join-Path $PSScriptRoot 'measure.ps1') } else { $lines = @($input) }
$now = (Get-Date).ToString('yyyy-MM-ddTHH:mm:sszzz', [Globalization.CultureInfo]::InvariantCulture)
$readings = @(foreach ($line in $lines) {
    if (-not "$line".Trim()) { continue }
    $metric, $value, $unit = "$line".Trim() -split '\s+'
    if ($value -notmatch '^-?[0-9]+([.][0-9]+)?$' -or -not $unit) { throw 'Each line must look like: weight 71.4 kg' }
    @{ metric = $metric; value = [decimal]::Parse($value, [Globalization.CultureInfo]::InvariantCulture); unit = "$unit"; start = $now }
})
if (-not $readings) { 'Nothing to send.'; exit }
if (-not (Test-Path $tokenFile)) { throw 'Not paired yet. Run it with the word pair first.' }
$token = [Net.NetworkCredential]::new('', (Get-Content $tokenFile | ConvertTo-SecureString)).Password
Send '/v1/generic/upload' @{ Authorization = "Bearer $token" } @{ format = 'vitalsink-generic-1'; source = $source; readings = $readings }
'@ | Set-Content -Encoding UTF8 "$env:LOCALAPPDATA\vitalsink\send.ps1"
