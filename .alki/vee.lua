local vee = { name = "vee", version = "2", permissions = { "programs", "files", "alki >= 0.0.2" } }

vee.files = {
  read = {
    "~/.vee/vms",
    "~/.vee/config.yaml",
  },
}

local reads = {
  list = true,
  status = true,
  ip = true,
  ports = true,
  logs = true,
  wait = true,
  screenshot = true,
  check = true,
  network = true,
  version = true,
  completion = true,
  help = true,
  view = true,
  tunnel = true,
  ssh = true,
}

local read_subs = {
  helios = { status = true, verify = true },
  debug = { trace = true, report = true, crashes = true },
  gpu = { list = true, status = true },
  mirror = { status = true },
}

local interactive = {
  start = "use vee start <vm> with the VM's name and no flags",
  dashboard = "vee dashboard is an interactive TUI; ask the user to run it",
  monitor = "vee monitor is an interactive console; use vee logs or vee status",
  mcp = "vee mcp is a long-running MCP server, not a one-shot command",
}

local writes = {
  create = "creates a VM: writes its config and disks under ~/.vee/vms",
  delete = "deletes VM config, disks and runtime state; ~/.vee/vms/<name>/backups stays",
  stop = "stops a running VM",
  config = "changes a VM's saved configuration",
  resize = "grows a VM's disk",
  move = "moves a VM's storage to another directory",
  backup = "backs up or restores a VM's disks",
  autostart = "changes whether a VM starts with the daemon",
  daemon = "installs or removes the vee daemon service on the host",
  mirror = "starts, stops or purges the host pacman mirror cache",
  pull = "downloads a distro image (large download; the Mac is on capped internet)",
  ["ssh-share"] = "shares the host SSH agent into a VM",
  gpu = "binds, unbinds or resizes host GPU devices",
  qmp = "sends a QMP command that can change a running VM",
  runner = "manages GitHub runner snapshots and keys",
  gamepad = "attaches the host game controller to a VM",
  debug = "sets up debugging tools inside a VM",
  cp = "copies files into a VM",
}

local function subcommand(args)
  local i = 1
  while args[i] ~= nil do
    local a = args[i]
    if a == "-v" or a == "--verbose" then
      i = i + 1
    elseif a == "--config" or a == "--mirror" then
      i = i + 2
    elseif a:sub(1, 9) == "--config=" or a:sub(1, 9) == "--mirror=" then
      i = i + 1
    else
      return a, i
    end
  end
  return nil, i
end

local function has(args, from, flag)
  for j = from, #args do
    local a = args[j]
    if a == "--" then
      return false
    end
    if a == flag or a:sub(1, #flag + 1) == flag .. "=" then
      return true
    end
  end
  return false
end

local function wants_help(args, from)
  for j = from, #args do
    if args[j] == "--" then
      return false
    end
    if args[j] == "-h" or args[j] == "--help" then
      return true
    end
  end
  return false
end

local function positionals(args, from)
  local out = {}
  local j = from
  while j <= #args do
    local a = args[j]
    if a == "-u" or a == "--user" or a == "--args" or a == "--timeout" or a == "--since" then
      j = j + 2
    elseif a:sub(1, 1) == "-" then
      j = j + 1
    else
      out[#out + 1] = a
      j = j + 1
    end
  end
  return out
end

local function names_guest(arg)
  local colon = arg:find(":", 1, true)
  if colon == nil then
    return false
  end
  return arg:sub(1, colon - 1):find("/", 1, true) == nil
end

local function rest(args, from)
  local out = {}
  for j = from, #args do
    out[#out + 1] = args[j]
  end
  return table.concat(out, " ")
end

local function ask(sub, args, i, effect)
  return "ask", {
    summary = "vee " .. rest(args, i),
    effect = effect or writes[sub] or ("vee " .. sub .. " may change a VM or the host"),
    writes = { "~/.vee" },
  }
end

vee.programs = {
  vee = {
    path = "~/.vee/bin/vee",
    read = { "~/.vee" },
    write = { "~/.vee" },
    env = { "DOCKER_HOST" },
    timeout = "4h",
    idle = "30m",
    shapes = {
      {
        "start",
        args = { "[%w][%w_.%-]*" },
        detach = "persist",
        timeout = "20m",
        ask = {
          summary = "starts a VM and leaves it running after alki exits",
          effect = "the VM keeps running until vee stop or /scripts stop",
          writes = { "~/.vee" },
        },
      },
    },
    allow = function(args)
      local sub, i = subcommand(args)
      if sub == nil then
        return false, "plain vee opens the interactive TUI; name a subcommand such as list, status, ssh"
      end
      if wants_help(args, i + 1) then
        return true
      end
      if interactive[sub] then
        return false, interactive[sub]
      end

      if sub == "ssh" then
        local dash = nil
        for j = i + 1, #args do
          if args[j] == "--" then
            dash = j
            break
          end
        end
        if dash == nil or dash == #args then
          return false, "vee ssh without a remote command opens an interactive shell; pass -- <command> [args...]"
        end
        return true
      end

      if sub == "config" then
        local flags = {}
        for j = i + 1, #args do
          if args[j]:sub(1, 1) == "-" then
            flags[#flags + 1] = args[j]
          end
        end
        if #flags == 0 then
          return false, "vee config without flags opens the TUI editor; read the VM's config with vee config <name> --export instead"
        end
        if #flags == 1 and flags[1] == "--export" then
          return true
        end
        if has(args, i + 1, "--import") then
          return ask(sub, args, i, "replaces the VM's whole config with the imported file")
        end
        return ask(sub, args, i)
      end

      if sub == "create" then
        if not (has(args, i + 1, "--template") or has(args, i + 1, "--boot-disk") or has(args, i + 1, "--data-disk")
              or has(args, i + 1, "--ipsw") or has(args, i + 1, "--macosvm-dir") or has(args, i + 1, "--skip-first-boot")) then
          return false, "vee create without --template opens the interactive form; pass --template=NAME"
        end
        if has(args, i + 1, "--reinstall") then
          return ask(sub, args, i, "deletes the VM's disk and config, then reinstalls it from scratch")
        end
        return ask(sub, args, i)
      end

      if sub == "stop" and has(args, i + 1, "--force") then
        return ask(sub, args, i, "kills the VM process with SIGKILL; unsynced guest writes are lost")
      end

      if sub == "cp" then
        local pos = positionals(args, i + 1)
        if #pos == 2 and names_guest(pos[1]) and not names_guest(pos[2]) then
          return true
        end
        return ask(sub, args, i)
      end

      if sub == "qmp" then
        local pos = positionals(args, i + 1)
        local cmd = pos[2]
        if cmd ~= nil and cmd:sub(1, 6) == "query-" and not has(args, i + 1, "--stdin") then
          return true
        end
        return ask(sub, args, i)
      end

      if sub == "autostart" then
        local pos = positionals(args, i + 1)
        if #pos == 1 then
          return true
        end
        return ask(sub, args, i)
      end

      if read_subs[sub] ~= nil then
        local pos = positionals(args, i + 1)
        if pos[1] ~= nil and read_subs[sub][pos[1]] then
          return true
        end
        return ask(sub, args, i)
      end

      if reads[sub] then
        return true
      end

      return ask(sub, args, i)
    end,
  },
}

return vee
