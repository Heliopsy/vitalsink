mkdir -p ~/.local/bin ~/.config/vitalsink
chmod 700 ~/.config/vitalsink
cat > ~/.local/bin/vitalsink-send <<'END'
#!/bin/sh
# Sends values to vitalsink. It reads lines such as: weight 71.4 kg
#   vitalsink-send pair   asks for the code and stores the token
#   vitalsink-send run    sends what ~/.config/vitalsink/measure prints
set -eu
server='https://vitalsink.example'
source='My script' # the name of this data in vitalsink
folder="$HOME/.config/vitalsink"
umask 077

if [ "${1:-}" = pair ]; then
    printf 'Code: '
    read -r code
    answer=$(printf '{"code": "%s"}' "$code" |
        curl --silent --show-error --data-binary @- "$server/v1/generic/pair")
    token=$(printf '%s' "$answer" | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
    if [ -z "$token" ]; then
        echo "Not paired: $answer" >&2
        exit 1
    fi
    rm -f "$folder/header"
    printf 'Authorization: Bearer %s\n' "$token" > "$folder/header"
    echo 'Paired.'
    exit
fi

if [ ! -f "$folder/header" ]; then
    echo 'Not paired yet. Run: vitalsink-send pair' >&2
    exit 1
fi
if [ "${1:-}" = run ]; then
    values=$("$folder/measure")
else
    values=$(cat)
fi
# Adds the colon that is missing in the offset: +0200 becomes +02:00
now=$(date +%Y-%m-%dT%H:%M:%S%z | sed 's/..$/:&/')
readings=$(printf '%s\n' "$values" | LC_ALL=C awk -v now="$now" '
    NF == 0 { next }
    NF != 3 || $1 !~ /^[a-z0-9_]+$/ || $2 !~ /^-?[0-9]+([.][0-9]+)?$/ || $3 !~ "^[A-Za-z0-9/%_]+$" {
        print "Line " NR " must look like: weight 71.4 kg" > "/dev/stderr"
        exit 1
    }
    { printf "%s{\"metric\":\"%s\",\"value\":%s,\"unit\":\"%s\",\"start\":\"%s\"}", comma, $1, $2, $3, now; comma = "," }')
if [ -z "$readings" ]; then
    echo 'Nothing to send.'
    exit
fi
printf '{"format":"vitalsink-generic-1","source":"%s","readings":[%s]}' "$source" "$readings" |
    curl --silent --show-error --fail-with-body --retry 3 \
        --header "@$folder/header" --data-binary @- "$server/v1/generic/upload"
END
chmod 700 ~/.local/bin/vitalsink-send
