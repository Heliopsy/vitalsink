mkdir -p ~/Library/LaunchAgents ~/Library/Logs
cat > ~/Library/LaunchAgents/local.vitalsink-send.plist <<END
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>local.vitalsink-send</string>
    <key>ProgramArguments</key>
    <array>
        <string>$HOME/.local/bin/vitalsink-send</string>
        <string>run</string>
    </array>
    <key>StartCalendarInterval</key>
    <dict>
        <key>Minute</key>
        <integer>17</integer>
    </dict>
    <key>StandardOutPath</key>
    <string>$HOME/Library/Logs/vitalsink-send.log</string>
    <key>StandardErrorPath</key>
    <string>$HOME/Library/Logs/vitalsink-send.log</string>
</dict>
</plist>
END
chmod 600 ~/Library/LaunchAgents/local.vitalsink-send.plist
launchctl bootstrap "gui/$(id -u)" ~/Library/LaunchAgents/local.vitalsink-send.plist
