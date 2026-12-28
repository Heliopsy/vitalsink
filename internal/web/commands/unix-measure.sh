cat > ~/.config/vitalsink/measure <<'END'
#!/bin/sh
# Print one line per value, for example with the
# command that reads your device:
# echo "weight $(read-my-scale) kg"
END
chmod 700 ~/.config/vitalsink/measure
