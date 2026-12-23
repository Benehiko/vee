set -u

if [ $# -lt 3 ]; then
  echo "usage: play-log <vm> <veneer game id> <process name> [veneer key=value...]" >&2
  exit 2
fi

vm=$1
game=$2
match=$3
shift 3

vee="$HOME/.vee/bin/vee"
dir="$HOME/.vee/vms/$vm/play/$(date +%Y%m%d-%H%M%S)"
mkdir -p "$dir"

guest() {
  "$vee" ssh "$vm" -- sh -c "$1" 2>/dev/null
}

power() {
  watts=$(pmset -g adapter | awk '/Wattage/{print $3}')
  battery=$(pmset -g batt | awk -F'[\t;]' '/InternalBattery/{print $2 "," $3}')
  echo "charger ${watts:-none}, battery $battery"
}

mac_window() {
  tail -n 16 "$dir/mac.jsonl" | head -n 15 | jq -cs '
    def avg(f): if length > 0 then (map(f) | add / length) else 0 end;
    def clock: ([.cpu_tiers[-1].cores[] | .active_ratio] | add) as $busy
      | if $busy > 0 then ([.cpu_tiers[-1].cores[] | .active_ratio * .freq_mhz] | add / $busy) else 0 end;
    {
      cpu_c: avg(.temp.cpu_temp_avg // 0),
      gpu_c: avg(.temp.gpu_temp_avg // 0),
      pcore_mhz: avg(clock),
      gpu_mhz: avg(.gpu_freq_mhz),
      gpu_capacity: avg(.gpu_scaled_ratio),
      system_w: avg(.sys_power)
    }'
}

summary() {
  {
    echo "Play log: $game on $vm"
    echo
    jq -rs '
      def avg(f): [.[] | f | select(. != null)] | if length > 0 then add / length else null end;
      def top(f): [.[] | f | select(. != null)] | max;
      def r: if . == null then "n/a" else (. * 10 | round / 10 | tostring) end;
      def clock: ([.cpu_tiers[-1].cores[] | .active_ratio] | add) as $busy
        | if $busy > 0 then ([.cpu_tiers[-1].cores[] | .active_ratio * .freq_mhz] | add / $busy) else null end;
      def row(name; f; unit): "  \(name): average \(avg(f) | r)\(unit), highest \(top(f) | r)\(unit)";
      "Mac (\(length) samples)",
      row("CPU temperature"; .temp.cpu_temp_avg; " C"),
      row("GPU temperature"; .temp.gpu_temp_avg; " C"),
      row("CPU active"; .cpu_active_ratio * 100; "%"),
      row("Performance cores active"; .cpu_tiers[-1].active_ratio * 100; "%"),
      row("Performance core clock while busy"; clock; " MHz"),
      row("GPU active"; .gpu_active_ratio * 100; "%"),
      row("GPU of its full speed"; .gpu_scaled_ratio * 100; "%"),
      row("GPU clock"; .gpu_freq_mhz; " MHz"),
      row("Memory used"; .memory.ram_usage / 1073741824; " GiB"),
      row("Swap used"; .memory.swap_usage / 1073741824; " GiB"),
      row("CPU power"; .cpu_power; " W"),
      row("GPU power"; .gpu_power; " W"),
      row("Chip power"; .chip_power // .all_power; " W"),
      row("System power"; .sys_power; " W"),
      row("Fan"; ([.fans[]?.rpm] | max); " rpm"),
      "  Memory total: \(.[0].memory.ram_total / 1073741824 | r) GiB"
    ' "$dir/mac.jsonl"
    echo "  Power at the start: $(cat "$dir/power-start.txt")"
    echo "  Power at the end:   $(power)"
    echo
    awk -F, 'NR > 1 {
        n++; c += $2; if ($2 > cm) cm = $2; m += $3; if ($3 > mm) mm = $3; t = $4
        g += $5; if ($5 > gm) gm = $5; s = $6 > s ? $6 : s
      }
      END {
        if (!n) { print "VM: no samples"; exit }
        printf "VM (%d samples)\n", n
        printf "  CPU busy: average %.1f%%, highest %.1f%%\n", c / n, cm
        printf "  Memory used: average %.1f GiB, highest %.1f GiB of %.1f GiB\n", m / n / 1024, mm / 1024, t / 1024
        printf "  Game memory: average %.1f GiB, highest %.1f GiB\n", g / n / 1024, gm / 1024
        printf "  Swap used: highest %.1f GiB\n", s / 1024
      }' "$dir/vm.csv"
    echo
    echo "Frames, one line per 30 seconds"
    {
      echo "time fps median_ms p99_ms longest_ms late gpu_capacity render_thread vm_cpu cpu_C gpu_C pcore_MHz gpu_MHz system_W"
      jq -r '
        def f(n): (. * n | round / n | tostring);
        "\(.time) \(.fps | f(10)) \(.p50_ms | f(10)) \(.p99_ms | f(10)) \(.max_ms | f(1)) \(.hitch_total) \(.mac.gpu_capacity * 100 | f(1))% \(.render_thread * 100 | f(1))% \(.guest_busy * 100 | f(1))% \(.mac.cpu_c | f(1)) \(.mac.gpu_c | f(1)) \(.mac.pcore_mhz | f(1)) \(.mac.gpu_mhz | f(1)) \(.mac.system_w | f(1))"
      ' "$dir/frames.jsonl"
    } | awk '{ printf " "; for (i = 1; i <= NF; i++) printf " %-*s", i == 1 ? 8 : 13, $i; print "" }'
    echo
    echo "Pipeline waits of 100 ms or more: $(tail -c "+$log_start" "$log" | grep -acE 'bind waited [0-9]{3,}\.')"
    echo "Failed pipelines: $(tail -c "+$log_start" "$log" | grep -acE 'Pipelines failed')"
  } > "$dir/summary.txt" 2> "$dir/summary.err"
}

record() {
  log="$HOME/.vee/vms/$vm/qemu.log"
  log_start=$(($(stat -c %s "$log") + 1))

  power > "$dir/power-start.txt"
  macmon pipe -i 2000 > "$dir/mac.jsonl" 2> "$dir/mac.err" &
  mac_pid=$!

  guest "
    echo time,cpu_percent,mem_used_mib,mem_total_mib,game_mib,swap_used_mib
    pb=0; pt=0
    while :; do
      read -r _ u n s i w q sq st _ < /proc/stat
      b=\$((u + n + s + q + sq + st)); t=\$((b + i + w))
      p=\$(pgrep '$match' | head -1)
      g=0; [ -n \"\$p\" ] && g=\$(awk '/^VmRSS/{print int(\$2 / 1024)}' /proc/\$p/status 2>/dev/null)
      awk -v b=\$((b - pb)) -v t=\$((t - pt)) -v g=\"\${g:-0}\" -v now=\$(date +%s) '
        /^MemTotal/{mt=\$2} /^MemAvailable/{ma=\$2} /^SwapTotal/{st=\$2} /^SwapFree/{sf=\$2}
        END{printf \"%d,%.1f,%d,%d,%d,%d\\n\", now, t ? 100 * b / t : 0, (mt - ma) / 1024, mt / 1024, g, (st - sf) / 1024}' /proc/meminfo || exit
      pb=\$b; pt=\$t
      sleep 2
    done" > "$dir/vm.csv" &
  vm_pid=$!

  trap 'kill "$mac_pid" "$vm_pid" 2>/dev/null' EXIT

  guest "systemd-run --user --collect --unit=play-log-game \$HOME/.local/bin/veneer run $game $*" > "$dir/launch.txt"

  tries=0
  until guest "pgrep '$match' >/dev/null"; do
    tries=$((tries + 1))
    if [ "$tries" -gt 90 ]; then
      echo "the game did not start" > "$dir/summary.txt"
      return
    fi
    sleep 2
  done

  misses=0
  while [ "$misses" -lt 2 ]; do
    now=$(date +%H:%M:%S)
    "$vee" debug trace "$vm" -d 30s --match "$match" --json > "$dir/last-trace.json" 2>> "$dir/trace.err"
    jq -c --arg time "$now" --argjson mac "$(mac_window)" \
      'select(.fps != null and .fps > 0) | {time: $time, mac: $mac} + .' "$dir/last-trace.json" >> "$dir/frames.jsonl"
    if guest "pgrep '$match' >/dev/null"; then misses=0; else misses=$((misses + 1)); fi
  done

  kill "$mac_pid" "$vm_pid" 2>/dev/null
  summary
}

touch "$dir/frames.jsonl"
record "$@" < /dev/null > "$dir/play-log.out" 2>&1 &
echo "recording to $dir until $match exits"
