#!/bin/bash
# Dijalankan di server: pasang plugin NOC dari /tmp, uji dulu, restart hanya bila lulus dan server tenang.
D=docker; $D ps >/dev/null 2>&1 || D='sudo -n docker'
C=hermes-agent-rljjjudcvyinzuci0ha7ip63
PY=/opt/hermes/.venv/bin/python3
DIR=/opt/data/plugins/noc

cat > /tmp/quiet.py <<'PYQ'
import re, time, datetime
L = [l for l in open("/opt/data/logs/gateway.log", errors="ignore").read().splitlines()[-400:] if re.search(r"inbound message|response ready|Sending response|Queued inbound", l)]
t = datetime.datetime.strptime(L[-1][:19], "%Y-%m-%d %H:%M:%S").replace(tzinfo=datetime.timezone.utc).timestamp() if L else 0
print(int(time.time() - t))
PYQ
$D cp /tmp/quiet.py $C:/tmp/quiet.py

BAK=$($D exec $C sh -c "ls $DIR | grep -c '^__init__.py.bak'")
$D exec -u hermes $C sh -c "cp $DIR/__init__.py $DIR/__init__.py.bak$((BAK+30))"
$D cp /tmp/noc_init.new $C:$DIR/__init__.py
$D cp /tmp/noc_selftest.new $C:$DIR/selftest.py
$D exec $C chown hermes:hermes $DIR/__init__.py $DIR/selftest.py

$D exec $C $PY $DIR/selftest.py > /tmp/st.out 2>&1; RC=$?
grep -E 'FAIL|HASIL|verifikasi nyata|Traceback|Error' /tmp/st.out
[ $RC -eq 0 ] || { echo "UJI GAGAL, TIDAK DIRESTART (berkas sudah tersalin; cadangan __init__.py.bak$((BAK+30)))"; exit 4; }

for i in $(seq 1 30); do
  AGE=$($D exec $C $PY /tmp/quiet.py)
  N=$($D exec $C sh -c 'grep -o "\"active_agents\":[0-9]*" /opt/data/gateway_state.json' | grep -o '[0-9]*$')
  echo "cek $i: sepi=${AGE}s agen=$N"
  [ "$AGE" -ge 90 ] && [ "$N" = 0 ] && break
  sleep 10
done
{ [ "$AGE" -ge 90 ] && [ "$N" = 0 ]; } || { echo "TIDAK TENANG, BELUM DIRESTART (berkas sudah tersalin)"; exit 3; }

$D exec $C /command/s6-svc -t /run/service/gateway-default && echo RESTART_SENT
sleep 100
$D exec $C sh -c 'grep -o "\"whatsapp\":{[^}]*}" /opt/data/gateway_state.json; grep -c "auto-resume" /opt/data/logs/gateway.log; grep -E "noc-notify" /opt/data/logs/errors.log | tail -2 | cut -c1-170; ls /opt/data/noc_notify.json 2>&1 | tail -1'
