// vee-gamepad-helper reads a game controller through Apple's GameController
// framework and writes its state to stdout, one line per change, for vee's
// gamepad bridge. It reads rumble requests from stdin and plays them on the
// controller with Core Haptics. macOS keeps its own driver for the controller,
// so no root and no USB capture are needed.
//
// Output lines:
//   C <name>                              a controller became active
//   D                                     the active controller went away
//   S <buttons> <lx> <ly> <rx> <ry> <lt> <rt> <hatx> <haty>
//       buttons: hex bitmask (see Button); sticks: -32768..32767 with up and
//       right positive; triggers: 0..1023; hat: -1, 0 or 1.
// Input lines:
//   R <strong> <weak> <ms>                rumble; magnitudes 0..65535, ms 0 = until the next R
//
// macOS refuses controller haptics to this helper (gamecontrollerd drops the
// connection), so rumble requests are logged once and then ignored.
import CoreHaptics
import Foundation
import GameController

enum Button: UInt32 {
    case a = 0x1, b = 0x2, x = 0x4, y = 0x8
    case leftShoulder = 0x10, rightShoulder = 0x20
    case view = 0x40, menu = 0x80, home = 0x100
    case leftThumb = 0x200, rightThumb = 0x400, share = 0x800
}

setvbuf(stdout, nil, _IOLBF, 0)

final class Bridge {
    private var active: GCController?
    private var last = ""
    private var rumble: [GCHapticsLocality: CHHapticEngine] = [:]
    private var players: [CHHapticAdvancedPatternPlayer] = []
    private var rumbleFailed = false

    func start() {
        GCController.shouldMonitorBackgroundEvents = true
        let nc = NotificationCenter.default
        nc.addObserver(forName: .GCControllerDidConnect, object: nil, queue: .main) { [weak self] n in
            self?.attach(n.object as? GCController)
        }
        nc.addObserver(forName: .GCControllerDidDisconnect, object: nil, queue: .main) { [weak self] n in
            guard let self, let c = n.object as? GCController, c === self.active else { return }
            self.active = nil
            self.rumble = [:]
            print("D")
            self.attach(GCController.controllers().first { $0.extendedGamepad != nil })
        }
        GCController.startWirelessControllerDiscovery {}
        attach(GCController.controllers().first { $0.extendedGamepad != nil })
        Thread { self.readCommands() }.start()
    }

    private func attach(_ c: GCController?) {
        guard active == nil, let c, let pad = c.extendedGamepad else { return }
        active = c
        print("C \(c.vendorName ?? "Controller")")
        pad.valueChangedHandler = { [weak self] pad, _ in self?.emit(pad) }
        emit(pad)
        if let h = c.haptics {
            for loc in [GCHapticsLocality.leftHandle, .rightHandle] where h.supportedLocalities.contains(loc) {
                if let e = h.createEngine(withLocality: loc) {
                    e.isAutoShutdownEnabled = true
                    rumble[loc] = e
                }
            }
            if rumble.isEmpty, let e = h.createEngine(withLocality: .default) {
                rumble[.default] = e
            }
        }
    }

    private func emit(_ p: GCExtendedGamepad) {
        var b: UInt32 = 0
        func set(_ on: Bool, _ v: Button) { if on { b |= v.rawValue } }
        set(p.buttonA.isPressed, .a); set(p.buttonB.isPressed, .b)
        set(p.buttonX.isPressed, .x); set(p.buttonY.isPressed, .y)
        set(p.leftShoulder.isPressed, .leftShoulder); set(p.rightShoulder.isPressed, .rightShoulder)
        set(p.buttonOptions?.isPressed ?? false, .view); set(p.buttonMenu.isPressed, .menu)
        set(p.buttonHome?.isPressed ?? false, .home)
        set(p.leftThumbstickButton?.isPressed ?? false, .leftThumb)
        set(p.rightThumbstickButton?.isPressed ?? false, .rightThumb)
        if let x = p as? GCXboxGamepad { set(x.buttonShare?.isPressed ?? false, .share) }
        func stick(_ v: Float) -> Int { Int((max(-1, min(1, v)) * 32767).rounded()) }
        func trig(_ v: Float) -> Int { Int((max(0, min(1, v)) * 1023).rounded()) }
        let hx = p.dpad.right.isPressed ? 1 : (p.dpad.left.isPressed ? -1 : 0)
        let hy = p.dpad.up.isPressed ? 1 : (p.dpad.down.isPressed ? -1 : 0)
        let line = "S \(String(b, radix: 16)) \(stick(p.leftThumbstick.xAxis.value)) \(stick(p.leftThumbstick.yAxis.value)) " +
            "\(stick(p.rightThumbstick.xAxis.value)) \(stick(p.rightThumbstick.yAxis.value)) " +
            "\(trig(p.leftTrigger.value)) \(trig(p.rightTrigger.value)) \(hx) \(hy)"
        if line != last {
            last = line
            print(line)
        }
    }

    private func readCommands() {
        while let line = readLine() {
            let f = line.split(separator: " ")
            guard f.first == "R", f.count == 4,
                  let strong = Float(f[1]), let weak = Float(f[2]), let ms = Double(f[3]) else { continue }
            DispatchQueue.main.async { self.play(strong: strong / 65535, weak: weak / 65535, ms: ms) }
        }
        exit(0)
    }

    private func play(strong: Float, weak: Float, ms: Double) {
        for p in players { try? p.stop(atTime: CHHapticTimeImmediate) }
        players = []
        guard !rumbleFailed, strong > 0 || weak > 0 else { return }
        let seconds = ms > 0 ? ms / 1000 : 30
        for (loc, engine) in rumble {
            let level: Float
            switch loc {
            case .leftHandle: level = strong
            case .rightHandle: level = weak
            default: level = max(strong, weak)
            }
            guard level > 0 else { continue }
            let event = CHHapticEvent(eventType: .hapticContinuous, parameters: [
                CHHapticEventParameter(parameterID: .hapticIntensity, value: level),
                CHHapticEventParameter(parameterID: .hapticSharpness, value: loc == .rightHandle ? 0.8 : 0.3),
            ], relativeTime: 0, duration: seconds)
            do {
                try engine.start()
                let player = try engine.makeAdvancedPlayer(with: CHHapticPattern(events: [event], parameters: []))
                try player.start(atTime: CHHapticTimeImmediate)
                players.append(player)
            } catch {
                rumbleFailed = true
                FileHandle.standardError.write("vee-gamepad-helper: rumble unavailable (\(error.localizedDescription)); ignoring rumble requests\n".data(using: .utf8)!)
                return
            }
        }
    }
}

let bridge = Bridge()
bridge.start()
RunLoop.main.run()
