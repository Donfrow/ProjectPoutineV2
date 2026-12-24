set -eu
umask 077
cd /voice-runtime
mkdir conf log run db temp cache storage recordings
printf %s disposable-terminal-claim >fresh-claim-retire-fixture
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' >transfer-qa-credential
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' >station-qa-key
cat /proc/sys/kernel/random/uuid >station-qa-runtime
test "$(wc -c <transfer-qa-credential)" -eq 64
test "$(wc -c <station-qa-key)" -eq 64
password=$(cat transfer-qa-credential)
printf '[voice-switch]\nhost => 127.0.0.1\nport => 8021\npassword => %s\n' "$password" >.fs_cli_conf
cat >conf/freeswitch.xml <<'XML'
<document type="freeswitch/xml"><section name="configuration" description="ProjectPoutine V2 local voice"><configuration name="switch.conf" description="Voice lab limits"><settings><param name="max-sessions" value="8" /><param name="sessions-per-second" value="3" /><param name="rtp-start-port" value="16384" /><param name="rtp-end-port" value="16407" /></settings></configuration><configuration name="modules.conf" description="Voice lab modules"><modules><load module="mod_console" /><load module="mod_commands" /><load module="mod_dptools" /><load module="mod_dialplan_xml" /><load module="mod_sofia" /><load module="mod_event_socket" /><load module="mod_tone_stream" /><load module="mod_native_file" /></modules></configuration><configuration name="event_socket.conf" description="Local ESL"><settings><param name="listen-ip" value="127.0.0.1" /><param name="listen-port" value="8021" /><param name="password" value="PRIVATE_PASSWORD" /><param name="apply-inbound-acl" value="loopback.auto" /><param name="stop-on-bind-error" value="true" /><param name="nat-map" value="false" /></settings></configuration><configuration name="sofia.conf" description="Local SIP"><profiles><profile name="voice-switch"><settings><param name="sip-ip" value="127.0.0.1" /><param name="sip-port" value="5060" /><param name="rtp-ip" value="127.0.0.1" /><param name="ext-sip-ip" value="127.0.0.1" /><param name="ext-rtp-ip" value="127.0.0.1" /><param name="context" value="voice-switch" /><param name="dialplan" value="XML" /><param name="apply-inbound-acl" value="loopback.auto" /><param name="local-network-acl" value="loopback.auto" /><param name="auth-calls" value="false" /><param name="disable-register" value="true" /><param name="disable-transfer" value="true" /><param name="manage-presence" value="false" /><param name="inbound-codec-prefs" value="PCMU" /><param name="outbound-codec-prefs" value="PCMU" /></settings></profile><profile name="voice-callback-station"><settings><param name="sip-ip" value="127.0.0.1" /><param name="sip-port" value="5074" /><param name="rtp-ip" value="127.0.0.1" /><param name="ext-sip-ip" value="127.0.0.1" /><param name="ext-rtp-ip" value="127.0.0.1" /><param name="context" value="voice-callback-station" /><param name="dialplan" value="XML" /><param name="apply-inbound-acl" value="loopback.auto" /><param name="local-network-acl" value="loopback.auto" /><param name="auth-calls" value="false" /><param name="disable-register" value="true" /><param name="disable-transfer" value="true" /><param name="manage-presence" value="false" /><param name="inbound-codec-prefs" value="PCMU" /><param name="outbound-codec-prefs" value="PCMU" /><param name="bind-params" value="transport=udp" /></settings></profile><profile name="voice-callback-guard"><settings><param name="sip-ip" value="127.0.0.1" /><param name="sip-port" value="5072" /><param name="rtp-ip" value="127.0.0.1" /><param name="ext-sip-ip" value="127.0.0.1" /><param name="ext-rtp-ip" value="127.0.0.1" /><param name="context" value="voice-callback-guard-disabled" /><param name="dialplan" value="XML" /><param name="apply-inbound-acl" value="loopback.auto" /><param name="local-network-acl" value="loopback.auto" /><param name="auth-calls" value="false" /><param name="disable-register" value="true" /><param name="disable-transfer" value="true" /><param name="manage-presence" value="false" /><param name="inbound-codec-prefs" value="PCMU" /><param name="outbound-codec-prefs" value="PCMU" /><param name="bind-params" value="transport=udp" /></settings></profile></profiles></configuration></section><section name="dialplan" description="Local synthetic destination"><context name="voice-switch"><extension name="voice-switch-echo"><condition field="destination_number" expression="^7001$"><action application="answer" /><action application="echo" /></condition></extension><extension name="voice-switch-observation"><condition field="destination_number" expression="^7002$"><action application="set" data="poutine_voice_observer=v2-park" /><action application="set" data="park_timeout=20" /><action application="answer" /><action application="park" /></condition></extension><extension name="voice-switch-admission"><condition field="destination_number" expression="^7003$"><action application="set" data="poutine_voice_observer=v2-admission" /><action application="set" data="sip_copy_custom_headers=false" /><!-- DTMF events need the private operation marker from this channel. --><action application="verbose_events" /><action application="set" data="playback_terminators=none" /><action application="set" data="hangup_after_bridge=true" /><action application="set" data="park_timeout=20:ALLOTTED_TIMEOUT" /><action application="answer" /><action application="sched_hangup" data="+45 ALLOTTED_TIMEOUT" /><action application="set" data="max_session_transfers=2" /><action application="park" /></condition></extension><extension name="voice-switch-station"><condition field="destination_number" expression="^7004$"><action application="set" data="poutine_voice_observer=v2-station" /><action application="set" data="sip_copy_custom_headers=false" /><action application="set" data="hangup_after_bridge=true" /><action application="set" data="park_timeout=8:ALLOTTED_TIMEOUT" /><action application="answer" /><action application="sched_hangup" data="+45 ALLOTTED_TIMEOUT" /><action application="park" /></condition></extension></context><context name="voice-transfer"><extension name="voice-private-cold-repark"><condition field="${poutine_voice_observer}" expression="^v2-admission$" break="on-false" /><condition field="destination_number" expression="^7005$"><action application="set" data="poutine_voice_observer=v2-transfer-park" /><action application="set" data="hangup_after_bridge=true" /><action application="set" data="park_timeout=8:ALLOTTED_TIMEOUT" /><action application="park" /></condition></extension></context><context name="voice-callback-station">
  <extension name="protected-callback-station">
    <condition field="destination_number" expression="^7004$">
      <action application="answer" />
      <action application="set" data="park_timeout=5:ALLOTTED_TIMEOUT" />
      <action application="park" />
    </condition>
  </extension>
</context><context name="voice-callback-qualification">
  <extension name="voice-private-recipient-park">
    <condition field="${poutine_voice_observer}" expression="^v2-callback-recipient$" break="on-false" />
    <condition field="destination_number" expression="^7006$">
      <action application="sched_hangup" data="${poutine_callback_cutoff} ALLOTTED_TIMEOUT" />
      <action application="set" data="park_timeout=22:ALLOTTED_TIMEOUT" />
      <action application="park" />
    </condition>
  </extension>
</context></section></document>
XML
sed -i "s/PRIVATE_PASSWORD/$password/" conf/freeswitch.xml
unset password
export POUTINE_STATION_FIXTURE=1 POUTINE_STATION_KEY_FILE=/voice-runtime/station-qa-key POUTINE_STATION_RUNTIME_FILE=/voice-runtime/station-qa-runtime
for actor in station-bridge-key station-recipient-admission-key station-recipient-receipt-signing-seed; do
  od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > "/voice-runtime/$actor"
  test "$(wc -c <"/voice-runtime/$actor")" -eq 64
  chmod 0400 "/voice-runtime/$actor"
done
export POUTINE_STATION_BRIDGE_KEY_FILE=/voice-runtime/station-bridge-key
export POUTINE_STATION_RECIPIENT_ADMISSION_KEY_FILE=/voice-runtime/station-recipient-admission-key
export POUTINE_STATION_RECIPIENT_RECEIPT_SEED_FILE=/voice-runtime/station-recipient-receipt-signing-seed
exec /opt/freeswitch/bin/freeswitch -nf -nc -nonat -nonatmap -base /voice-runtime -conf /voice-runtime/conf \
  -mod /opt/freeswitch/mod -log /voice-runtime/log -run /voice-runtime/run -db /voice-runtime/db -temp /voice-runtime/temp \
  -cache /voice-runtime/cache -storage /voice-runtime/storage -recordings /voice-runtime/recordings
