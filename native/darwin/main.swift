import AppKit
import ApplicationServices
import CoreGraphics
import CoreMedia
import Foundation
import ScreenCaptureKit

struct HelperError: Error, CustomStringConvertible {
    let message: String
    init(_ message: String) { self.message = message }
    var description: String { message }
}

func readExact(_ handle: FileHandle, _ count: Int) -> Data? {
    if count == 0 { return Data() }
    var data = Data()
    while data.count < count {
        let chunk = handle.readData(ofLength: count - data.count)
        if chunk.isEmpty { return nil }
        data.append(chunk)
    }
    return data
}

func be32(_ value: UInt32) -> Data {
    var big = value.bigEndian
    return withUnsafeBytes(of: &big) { Data($0) }
}

func readU32BE(_ data: Data, offset: Int) -> UInt32 {
    let start = data.startIndex + offset
    return (UInt32(data[start]) << 24) | (UInt32(data[start + 1]) << 16) |
        (UInt32(data[start + 2]) << 8) | UInt32(data[start + 3])
}

func readI32BE(_ data: Data, offset: Int) -> Int32 {
    return Int32(bitPattern: readU32BE(data, offset: offset))
}

func sendOK(_ output: FileHandle) {
    output.write(Data([0x4F]))
}

func sendError(_ output: FileHandle, _ message: String) {
    let bytes = Array(message.utf8.prefix(16384))
    var response = Data([0x45])
    response.append(be32(UInt32(bytes.count)))
    response.append(contentsOf: bytes)
    output.write(response)
}

func permissionError() -> String? {
    var problems: [String] = []
    if !CGPreflightScreenCaptureAccess() {
        problems.append("Screen Recording permission is not granted. Open System Settings > Privacy & Security > Screen Recording, click +, add /Applications/OpenRMMRemote.app (OpenRMM Remote), enable it, then retry. Do not grant Screen Recording to OpenRMM Agent/rmm-agent; macOS attributes remote desktop permissions to OpenRMMRemote.app.")
    }
    if !AXIsProcessTrusted() {
        problems.append("Accessibility permission is not granted. Open System Settings > Privacy & Security > Accessibility, click +, add /Applications/OpenRMMRemote.app (OpenRMM Remote), enable it, then retry. Do not grant Accessibility to OpenRMM Agent/rmm-agent; macOS attributes remote desktop permissions to OpenRMMRemote.app.")
    }
    if problems.isEmpty { return nil }
    return problems.joined(separator: " ")
}

final class CaptureBox {
    var image: CGImage?
    var error: String?
}

func captureImage() throws -> CGImage {
    guard #available(macOS 14.0, *) else {
        throw HelperError("macOS 14 or later is required for ScreenCaptureKit display capture")
    }
    let box = CaptureBox()
    let semaphore = DispatchSemaphore(value: 0)
    Task.detached {
        do {
            let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
            let mainID = CGMainDisplayID()
            guard let display = content.displays.first(where: { $0.displayID == mainID }) ?? content.displays.first else {
                throw HelperError("ScreenCaptureKit did not return any displays")
            }
            let filter = SCContentFilter(display: display, excludingWindows: [])
            let configuration = SCStreamConfiguration()
            configuration.width = display.width
            configuration.height = display.height
            configuration.minimumFrameInterval = CMTime(value: 1, timescale: 30)
            configuration.showsCursor = true
            configuration.pixelFormat = kCVPixelFormatType_32BGRA
            box.image = try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: configuration)
        } catch {
            box.error = error.localizedDescription
        }
        semaphore.signal()
    }
    semaphore.wait()
    if let message = box.error {
        throw HelperError(message)
    }
    guard let image = box.image else {
        throw HelperError("screen capture returned no image")
    }
    return image
}

func imageToRGBA(_ image: CGImage) throws -> (Int, Int, Data) {
    let width = image.width
    let height = image.height
    guard width > 0, height > 0 else {
        throw HelperError("captured frame is empty")
    }
    guard image.bitsPerComponent == 8, image.bitsPerPixel == 32,
          let provider = image.dataProvider, let source = provider.data else {
        throw HelperError("unsupported captured pixel format")
    }
    let sourceLength = CFDataGetLength(source)
    guard let sourcePtr = CFDataGetBytePtr(source) else {
        throw HelperError("captured frame has no pixel data")
    }
    let bytesPerRow = image.bytesPerRow
    guard bytesPerRow >= width * 4, sourceLength >= bytesPerRow * height else {
        throw HelperError("captured frame buffer is truncated")
    }
    let littleEndian = image.bitmapInfo.contains(.byteOrder32Little)
    var output = Data(count: width * height * 4)
    output.withUnsafeMutableBytes { raw in
        guard let base = raw.baseAddress else { return }
        let dst = base.assumingMemoryBound(to: UInt8.self)
        for y in 0..<height {
            let srcRow = sourcePtr.advanced(by: y * bytesPerRow)
            let dstRow = dst.advanced(by: y * width * 4)
            for x in 0..<width {
                let s = srcRow.advanced(by: x * 4)
                let d = dstRow.advanced(by: x * 4)
                if littleEndian {
                    d[0] = s[2]
                    d[1] = s[1]
                    d[2] = s[0]
                    d[3] = s[3]
                } else {
                    d[0] = s[0]
                    d[1] = s[1]
                    d[2] = s[2]
                    d[3] = s[3]
                }
            }
        }
    }
    return (width, height, output)
}

let eventSource = CGEventSource(stateID: .hidSystemState)
var pointerMask: UInt8 = 0
var modifierFlags: CGEventFlags = []

func displayMetrics() -> (CGRect, CGFloat, CGFloat) {
    let displayID = CGMainDisplayID()
    let bounds = CGDisplayBounds(displayID)
    let pixelWidth = max(CGFloat(CGDisplayPixelsWide(displayID)), 1)
    let pixelHeight = max(CGFloat(CGDisplayPixelsHigh(displayID)), 1)
    return (bounds, pixelWidth, pixelHeight)
}

func rfbPoint(x: Int32, y: Int32) -> CGPoint {
    let (bounds, pixelWidth, pixelHeight) = displayMetrics()
    return CGPoint(
        x: bounds.origin.x + CGFloat(x) * bounds.width / pixelWidth,
        y: bounds.origin.y + CGFloat(y) * bounds.height / pixelHeight
    )
}

func postMouse(_ type: CGEventType, at point: CGPoint, button: CGMouseButton) {
    guard let event = CGEvent(mouseEventSource: eventSource, mouseType: type, mouseCursorPosition: point, mouseButton: button) else { return }
    event.flags = modifierFlags
    event.post(tap: .cghidEventTap)
}

func injectPointer(mask: UInt8, x: Int32, y: Int32) {
    let point = rfbPoint(x: x, y: y)
    let previous = pointerMask
    let current = mask & ~UInt8(24)
    let buttonBits = UInt8(7)
    let previousButtons = previous & buttonBits
    let currentButtons = current & buttonBits
    let changedButtons = previousButtons ^ currentButtons

    // Post movement/drag only when no button transition is occurring. Down/up
    // events already carry the new cursor position, and posting a drag before
    // the initial mouseDown makes macOS see a stray drag at the click point.
    if currentButtons == 0 && previousButtons == 0 {
        postMouse(.mouseMoved, at: point, button: .left)
    } else if currentButtons != 0 && changedButtons == 0 {
        if currentButtons & 1 != 0 {
            postMouse(.leftMouseDragged, at: point, button: .left)
        } else if currentButtons & 4 != 0 {
            postMouse(.rightMouseDragged, at: point, button: .right)
        } else {
            postMouse(.otherMouseDragged, at: point, button: .center)
        }
    }

    if changedButtons & 1 != 0 {
        postMouse(currentButtons & 1 != 0 ? .leftMouseDown : .leftMouseUp, at: point, button: .left)
    }
    if changedButtons & 2 != 0 {
        postMouse(currentButtons & 2 != 0 ? .otherMouseDown : .otherMouseUp, at: point, button: .center)
    }
    if changedButtons & 4 != 0 {
        postMouse(currentButtons & 4 != 0 ? .rightMouseDown : .rightMouseUp, at: point, button: .right)
    }

    // RFB wheel bits are transient; pointerMask strips them so repeated wheel
    // events with the same bit still produce a scroll each time.
    if (mask & 8) != 0 {
        if let scroll = CGEvent(scrollWheelEvent2Source: eventSource, units: .line, wheelCount: 1, wheel1: 1, wheel2: 0, wheel3: 0) {
            scroll.flags = modifierFlags
            scroll.post(tap: .cghidEventTap)
        }
    }
    if (mask & 16) != 0 {
        if let scroll = CGEvent(scrollWheelEvent2Source: eventSource, units: .line, wheelCount: 1, wheel1: -1, wheel2: 0, wheel3: 0) {
            scroll.flags = modifierFlags
            scroll.post(tap: .cghidEventTap)
        }
    }
    pointerMask = current
}

// X11 keysyms mapped to macOS virtual keycodes (US layout) and whether Shift is required.
let keyMap: [UInt32: (CGKeyCode, Bool)] = [
    0x61: (0, false), 0x73: (1, false), 0x64: (2, false), 0x66: (3, false),
    0x68: (4, false), 0x67: (5, false), 0x7A: (6, false), 0x78: (7, false),
    0x63: (8, false), 0x76: (9, false), 0x62: (11, false), 0x71: (12, false),
    0x77: (13, false), 0x65: (14, false), 0x72: (15, false), 0x79: (16, false),
    0x74: (17, false), 0x31: (18, false), 0x32: (19, false), 0x33: (20, false),
    0x34: (21, false), 0x36: (22, false), 0x35: (23, false), 0x3D: (24, false),
    0x39: (25, false), 0x37: (26, false), 0x2D: (27, false), 0x38: (28, false),
    0x30: (29, false), 0x5D: (30, false), 0x6F: (31, false), 0x75: (32, false),
    0x5B: (33, false), 0x69: (34, false), 0x70: (35, false), 0x0D: (36, false),
    0x6C: (37, false), 0x6A: (38, false), 0x27: (39, false), 0x6B: (40, false),
    0x3B: (41, false), 0x5C: (42, false), 0x2C: (43, false), 0x2F: (44, false),
    0x6E: (45, false), 0x6D: (46, false), 0x2E: (47, false), 0x09: (48, false),
    0x20: (49, false), 0x60: (50, false), 0x7F: (51, false), 0x1B: (53, false),
    // Shifted printable symbols.
    0x21: (18, true), 0x40: (19, true), 0x23: (20, true), 0x24: (21, true),
    0x25: (23, true), 0x5E: (22, true), 0x26: (26, true), 0x2A: (28, true),
    0x28: (25, true), 0x29: (29, true), 0x5F: (27, true), 0x2B: (24, true),
    0x7B: (33, true), 0x7D: (30, true), 0x7C: (42, true), 0x3A: (41, true),
    0x22: (39, true), 0x3C: (43, true), 0x3E: (47, true), 0x3F: (44, true),
    0x7E: (50, true),
    // Navigation and function keys.
    0xFF08: (51, false), 0xFF09: (48, false), 0xFF0D: (36, false),
    0xFF1B: (53, false), 0xFFFF: (117, false), 0xFF50: (115, false),
    0xFF57: (119, false), 0xFF55: (116, false), 0xFF56: (121, false),
    0xFF51: (123, false), 0xFF53: (124, false), 0xFF52: (126, false),
    0xFF54: (125, false), 0xFFBE: (122, false), 0xFFBF: (120, false),
    0xFFC0: (99, false), 0xFFC1: (118, false), 0xFFC2: (96, false),
    0xFFC3: (97, false), 0xFFC4: (98, false), 0xFFC5: (100, false),
    0xFFC6: (101, false), 0xFFC7: (109, false), 0xFFC8: (103, false),
    0xFFC9: (111, false),
]

let modifierMap: [UInt32: (CGKeyCode, CGEventFlags)] = [
    0xFFE1: (56, .maskShift), 0xFFE2: (56, .maskShift),
    0xFFE3: (59, .maskControl), 0xFFE4: (62, .maskControl),
    0xFFE7: (58, .maskAlternate), 0xFFE9: (58, .maskAlternate),
    0xFFE8: (61, .maskAlternate), 0xFFEA: (61, .maskAlternate),
    0xFFEB: (55, .maskCommand), 0xFFEC: (54, .maskCommand),
]

func postKeyEvent(keycode: CGKeyCode, down: Bool, extraFlags: CGEventFlags) {
    guard let event = CGEvent(keyboardEventSource: eventSource, virtualKey: keycode, keyDown: down) else { return }
    event.flags = extraFlags
    event.post(tap: .cghidEventTap)
}

func postUnicodeKey(_ scalarValue: UInt32, down: Bool) {
    guard scalarValue <= 0x10FFFF, let scalar = UnicodeScalar(scalarValue) else { return }
    let units = Array(String(scalar).utf16)
    guard let event = CGEvent(keyboardEventSource: eventSource, virtualKey: 0, keyDown: down) else { return }
    event.flags = modifierFlags
    units.withUnsafeBufferPointer { buffer in
        if let base = buffer.baseAddress {
            event.keyboardSetUnicodeString(stringLength: units.count, unicodeString: base)
        }
    }
    event.post(tap: .cghidEventTap)
}

func injectKey(keysym: UInt32, down: Bool) {
    if let modifier = modifierMap[keysym] {
        if down {
            modifierFlags.insert(modifier.1)
        } else {
            modifierFlags.remove(modifier.1)
        }
        postKeyEvent(keycode: modifier.0, down: down, extraFlags: modifierFlags)
        return
    }
    if keysym >= 0x41 && keysym <= 0x5A {
        let lower = keysym + 0x20
        if let mapped = keyMap[lower] {
            postKeyEvent(keycode: mapped.0, down: down, extraFlags: modifierFlags.union(.maskShift))
            return
        }
    }
    if let mapped = keyMap[keysym] {
        var flags = modifierFlags
        if mapped.1 { flags.insert(.maskShift) }
        postKeyEvent(keycode: mapped.0, down: down, extraFlags: flags)
        return
    }
    if keysym <= 0xFFFF {
        postUnicodeKey(keysym, down: down)
    }
}

func readPasteboard() -> String {
    return NSPasteboard.general.string(forType: .string) ?? ""
}

func writePasteboard(_ text: String) -> Bool {
    let pasteboard = NSPasteboard.general
    pasteboard.clearContents()
    return pasteboard.setString(text, forType: .string)
}

func runHelper() {
    let input = FileHandle.standardInput
    let output = FileHandle.standardOutput
    while true {
        guard let command = readExact(input, 1) else { return }
        switch command[command.startIndex] {
        case 0x56: // V: verify permissions
            if let problem = permissionError() {
                sendError(output, problem)
            } else {
                sendOK(output)
            }
        case 0x43: // C: capture
            do {
                let image = try captureImage()
                let (width, height, rgba) = try imageToRGBA(image)
                var response = Data([0x4F])
                response.append(be32(UInt32(width)))
                response.append(be32(UInt32(height)))
                response.append(rgba)
                output.write(response)
            } catch {
                let message = (error as? HelperError)?.message ?? error.localizedDescription
                sendError(output, message)
            }
        case 0x50: // P: pointer (mask, x, y)
            guard let payload = readExact(input, 9) else { return }
            injectPointer(
                mask: payload[payload.startIndex],
                x: readI32BE(payload, offset: 1),
                y: readI32BE(payload, offset: 5)
            )
        case 0x4B: // K: key (down, keysym)
            guard let payload = readExact(input, 5) else { return }
            injectKey(
                keysym: readU32BE(payload, offset: 1),
                down: payload[payload.startIndex] != 0
            )
        case 0x52: // R: read clipboard
            let bytes = Array(readPasteboard().utf8.prefix(4 * 1024 * 1024))
            var response = Data([0x4F])
            response.append(be32(UInt32(bytes.count)))
            response.append(contentsOf: bytes)
            output.write(response)
        case 0x57: // W: write clipboard
            guard let lengthData = readExact(input, 4) else { return }
            let length = Int(readU32BE(lengthData, offset: 0))
            guard length <= 4 * 1024 * 1024, let payload = readExact(input, length) else { return }
            let text = String(data: payload, encoding: .utf8) ?? ""
            if writePasteboard(text) {
                sendOK(output)
            } else {
                sendError(output, "could not write the macOS pasteboard")
            }
        case 0x51: // Q: quit
            return
        default:
            sendError(output, "unknown helper command \(command[command.startIndex])")
            return
        }
    }
}

runHelper()
