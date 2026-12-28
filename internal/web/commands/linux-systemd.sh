mkdir -p ~/.config/systemd/user
cat > ~/.config/systemd/user/vitalsink-send.service <<'END'
[Unit]
Description=Send values to vitalsink

[Service]
Type=oneshot
ExecStart=%h/.local/bin/vitalsink-send run
END
cat > ~/.config/systemd/user/vitalsink-send.timer <<'END'
[Unit]
Description=Send values to vitalsink every hour

[Timer]
OnCalendar=hourly
Persistent=true

[Install]
WantedBy=timers.target
END
systemctl --user daemon-reload
systemctl --user enable --now vitalsink-send.timer
