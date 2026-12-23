{
  lib,
  writeShellScriptBin,
  coreutils,
  gawk,
  gnugrep,
  jq,
  macmon,
}:

writeShellScriptBin "play-log" ''
  export PATH=${
    lib.makeBinPath [
      coreutils
      gawk
      gnugrep
      jq
      macmon
    ]
  }:/usr/bin:/bin:/usr/sbin:/sbin
  ${builtins.readFile ../scripts/play-log.sh}
''
