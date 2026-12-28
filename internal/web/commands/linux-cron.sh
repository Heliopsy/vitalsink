(crontab -l 2>/dev/null; echo "17 * * * * $HOME/.local/bin/vitalsink-send run") | crontab -
