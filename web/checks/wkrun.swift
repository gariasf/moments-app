// Opens a check page in the system WebKit, Safari's engine, until killed or [seconds] pass.
// usage: wkrun <url> [seconds] [script file run at the start of each document]
import AppKit
import WebKit

let url = URL(string: CommandLine.arguments[1])!
let seconds = Double(CommandLine.arguments.count > 2 ? CommandLine.arguments[2] : "300")!
let app = NSApplication.shared
app.setActivationPolicy(.prohibited)  // never activated, so it never takes focus (.accessory does)

final class Visibility: NSObject, WKScriptMessageHandlerWithReply {
    func userContentController(
        _ controller: WKUserContentController, didReceive message: WKScriptMessage,
        replyHandler: @escaping @MainActor @Sendable (Any?, String?) -> Void
    ) {
        web.isHidden = message.body as? Bool ?? false
        replyHandler(nil, nil)
    }
}

final class Tap: NSObject, WKScriptMessageHandlerWithReply {
    func userContentController(
        _ controller: WKUserContentController, didReceive message: WKScriptMessage,
        replyHandler: @escaping @MainActor @Sendable (Any?, String?) -> Void
    ) {
        web.callAsyncJavaScript(
            "document.querySelector(selector).click()", arguments: ["selector": message.body as? String ?? ""],
            in: nil, in: .page
        ) { _ in replyHandler(nil, nil) }
    }
}

let config = WKWebViewConfiguration()
let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
let sound = query.contains { item in item.name == "sound" }
let taps = query.contains { item in item.name == "tap" }
config.mediaTypesRequiringUserActionForPlayback = sound ? [] : .audio
config.websiteDataStore = .nonPersistent()
config.userContentController.addScriptMessageHandler(Visibility(), contentWorld: .page, name: "setHidden")
config.userContentController.addScriptMessageHandler(Tap(), contentWorld: .page, name: "tap")
if CommandLine.arguments.count > 3 {
    let source = try! String(contentsOfFile: CommandLine.arguments[3], encoding: .utf8)
    config.userContentController.addUserScript(
        WKUserScript(source: source, injectionTime: .atDocumentStart, forMainFrameOnly: true, in: .page))
}
let rect = NSRect(x: 40, y: 40, width: 520, height: 340)
let web = WKWebView(frame: rect, configuration: config)
// The view, not the page, mutes sound and taps' sound: WebKit suspends silent playback once hidden.
if sound || taps {
    let setMuted = Selector(("_setPageMuted:"))
    let mutedState = Selector(("_mediaMutedState"))
    guard let setter = class_getInstanceMethod(WKWebView.self, setMuted),
        let getter = class_getInstanceMethod(WKWebView.self, mutedState)
    else {
        FileHandle.standardError.write(Data("no _setPageMuted: to keep the sound off the speakers\n".utf8))
        exit(3)
    }
    typealias SetPageMuted = @convention(c) (WKWebView, Selector, UInt) -> Void
    typealias MediaMutedState = @convention(c) (WKWebView, Selector) -> UInt
    unsafeBitCast(method_getImplementation(setter), to: SetPageMuted.self)(web, setMuted, 1)
    if unsafeBitCast(method_getImplementation(getter), to: MediaMutedState.self)(web, mutedState) & 1 == 0 {
        FileHandle.standardError.write(Data("the page didn't mute: its sound would reach the speakers\n".utf8))
        exit(3)
    }
}
let window = NSWindow(contentRect: rect, styleMask: [.titled], backing: .buffered, defer: false)
window.title = "Moments browser check (muted, closes itself)"
window.contentView = web
window.level = .floating  // kept visible: WebKit throttles hidden pages
window.orderFrontRegardless()
web.load(URLRequest(url: url))
DispatchQueue.main.asyncAfter(deadline: .now() + seconds) { exit(1) }

// A hidden window, under a locked or sleeping screen say, would get the page throttled until it
// times out, so it ends the run with the reason instead.
func endIfHidden() {
    if !window.occlusionState.contains(.visible) {
        FileHandle.standardError.write(Data("the window is hidden: is the screen locked or asleep?\n".utf8))
        exit(2)
    }
}
DispatchQueue.main.asyncAfter(deadline: .now() + 1) {
    endIfHidden()
    NotificationCenter.default.addObserver(
        forName: NSWindow.didChangeOcclusionStateNotification, object: window, queue: .main
    ) { _ in MainActor.assumeIsolated { endIfHidden() } }
}
app.run()
