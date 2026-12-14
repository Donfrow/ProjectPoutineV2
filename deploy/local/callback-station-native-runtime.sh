# Sourced by the pinned FreeSWITCH container before it starts the core.
station_sources=/callback-station-native
station_temp=
trap '[ -z "$station_temp" ] || rm -f "$station_temp"' EXIT
for station_file in station-qa-runtime station-qa-key station-bridge-key \
    station-recipient-admission-key station-recipient-receipt-signing-seed \
    station-physical-end-key station-connected-media-key; do
    station_value=$(cat "$station_sources/$station_file")
    if [ "$station_file" = station-qa-runtime ]; then
        printf '%s\n' "$station_value" | grep -Eq '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
    else
        case "$station_value" in
            ''|*[!0-9a-f]*) exit 1 ;;
        esac
        [ "${#station_value}" -eq 64 ]
        [ "$station_value" != "$ESL_PASSWORD" ]
    fi
    station_target="/voice-runtime/$station_file"
    station_temp=$(mktemp /voice-runtime/.station.XXXXXXXX)
    printf '%s' "$station_value" > "$station_temp"
    chmod 0400 "$station_temp"
    mv -f "$station_temp" "$station_target"
    station_temp=
done
trap - EXIT
unset station_sources station_file station_value station_target station_temp

# These names are part of the installed native core's ABI.
export POUTINE_STATION_FIXTURE=1
export POUTINE_STATION_RUNTIME_FILE=/voice-runtime/station-qa-runtime
export POUTINE_STATION_KEY_FILE=/voice-runtime/station-qa-key
export POUTINE_STATION_BRIDGE_KEY_FILE=/voice-runtime/station-bridge-key
export POUTINE_STATION_RECIPIENT_ADMISSION_KEY_FILE=/voice-runtime/station-recipient-admission-key
export POUTINE_STATION_RECIPIENT_RECEIPT_SEED_FILE=/voice-runtime/station-recipient-receipt-signing-seed
export POUTINE_STATION_PHYSICAL_END_KEY_FILE=/voice-runtime/station-physical-end-key
export POUTINE_STATION_CONNECTED_KEY_FILE=/voice-runtime/station-connected-media-key
