default:
    @just --list

# Everything CI runs, plus the secret scan
check: specs links workflows secrets

specs:
    openspec validate --all --strict --no-interactive

links:
    python3 scripts/check-links.py

workflows:
    actionlint

secrets:
    gitleaks dir . --redact --no-banner

# Show the architecture page on this machine only
diagram:
    python3 -m http.server 8765 --bind 127.0.0.1 --directory docs/architecture
