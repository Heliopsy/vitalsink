@'
# Print one line per value, for example with the
# command that reads your device:
# "weight $(Read-MyScale) kg"
'@ | Set-Content -Encoding UTF8 "$env:LOCALAPPDATA\vitalsink\measure.ps1"
