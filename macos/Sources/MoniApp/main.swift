#if os(macOS)
import AppKit
import Foundation
import IOKit.ps
import Network
import Security
import UserNotifications
import WebKit

/// Native macOS Menu Bar Shell for Moni.
/// Manages NSStatusItem (M1–M4), NSPopover hosting embedded WKWebView (?mode=native),
/// LSUIElement Hide Dock toggle (M5), Keychain master key bridge (NFR4),
/// NSWorkspace sleep/wake notifications (EC1), NWPathMonitor local offline detection (EC2),
/// battery power source monitoring (S2), UNUserNotificationCenter native alerts (A4),
/// and Terminal.app / iTerm2 SSH launcher (Q1).
final class MoniAppDelegate: NSObject, NSApplicationDelegate, WKScriptMessageHandler, UNUserNotificationCenterDelegate {
    private var statusItem: NSStatusItem!
    private var popover: NSPopover!
    private var webView: WKWebView!
    private var daemonProcess: Process?
    private var daemonPort: Int = 18492
    private var pathMonitor: NWPathMonitor?
    private let monitorQueue = DispatchQueue(label: "dev.moni.network")

    func applicationDidFinishLaunching(_ notification: Notification) {
        configureNotifications()
        startGoDaemon()
        setupStatusItem()
        setupPopover()
        observeSystemLifecycle()
    }

    func applicationWillTerminate(_ notification: Notification) {
        pathMonitor?.cancel()
        daemonProcess?.terminate()
    }

    private func configureNotifications() {
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        center.requestAuthorization(options: [.alert, .sound, .badge]) { _, _ in }
    }

    private func loadOrCreateKeychainMasterKeyHex() -> String? {
        let service = "dev.moni.vault.masterkey"
        let account = "moni-default"
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
        ]
        var item: CFTypeRef?
        if SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
           let data = item as? Data,
           let str = String(data: data, encoding: .utf8) {
            return str
        }
        var bytes = [UInt8](repeating: 0, count: 32)
        guard SecRandomCopyBytes(kSecRandomDefault, bytes.count, &bytes) == errSecSuccess else {
            return nil
        }
        let hex = bytes.map { String(format: "%02x", $0) }.joined()
        if let data = hex.data(using: .utf8) {
            let addQuery: [String: Any] = [
                kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: service,
                kSecAttrAccount as String: account,
                kSecValueData as String: data,
                kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
            ]
            SecItemAdd(addQuery as CFDictionary, nil)
        }
        return hex
    }

    private func startGoDaemon() {
        let bundleBin = Bundle.main.resourceURL?.appendingPathComponent("moni").path
        let devBin = FileManager.default.currentDirectoryPath + "/bin/moni"
        let binPath = (bundleBin != nil && FileManager.default.isExecutableFile(atPath: bundleBin!)) ? bundleBin! : devBin
        guard FileManager.default.isExecutableFile(atPath: binPath) else { return }

        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: binPath)
        proc.arguments = ["--listen", "127.0.0.1:\(daemonPort)", "--vault-key-mode", "keychain"]
        var env = ProcessInfo.processInfo.environment
        if let masterKey = loadOrCreateKeychainMasterKeyHex() {
            env["MONI_VAULT_MASTER_KEY"] = masterKey
        }
        proc.environment = env
        try? proc.run()
        daemonProcess = proc
    }

    private func setupStatusItem() {
        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        if let btn = statusItem.button {
            btn.image = NSImage(systemSymbolName: "waveform.path.ecg", accessibilityDescription: "Moni")
            btn.title = " Moni"
            btn.sendAction(on: [.leftMouseUp, .rightMouseUp])
            btn.target = self
            btn.action = #selector(handleStatusItemClick(_:))
        }
    }

    private func setupPopover() {
        let contentController = WKUserContentController()
        contentController.add(self, name: "moni")
        let config = WKWebViewConfiguration()
        config.userContentController = contentController

        webView = WKWebView(frame: NSRect(x: 0, y: 0, width: 408, height: 600), configuration: config)
        webView.setValue(false, forKey: "drawsBackground")
        if let url = URL(string: "http://127.0.0.1:\(daemonPort)/?mode=native") {
            webView.load(URLRequest(url: url))
        }

        let vc = NSViewController()
        vc.view = webView
        popover = NSPopover()
        popover.contentSize = NSSize(width: 408, height: 600)
        popover.behavior = .transient
        popover.contentViewController = vc
    }

    @objc private func handleStatusItemClick(_ sender: NSStatusBarButton) {
        guard let event = NSApp.currentEvent else { return }
        if event.type == .rightMouseUp {
            showQuickMenu(sender)
            return
        }
        togglePopover(sender)
    }

    private func togglePopover(_ sender: NSStatusBarButton) {
        if popover.isShown {
            popover.performClose(sender)
            postBackend(path: "/api/system/popover", body: ["open": false])
        } else {
            popover.show(relativeTo: sender.bounds, of: sender, preferredEdge: .minY)
            NSApp.activate(ignoringOtherApps: true)
            postBackend(path: "/api/system/popover", body: ["open": true])
        }
    }

    private func showQuickMenu(_ sender: NSStatusBarButton) {
        let menu = NSMenu()
        menu.addItem(withTitle: "立即刷新 / Refresh Now", action: #selector(menuRefresh), keyEquivalent: "r")
        menu.addItem(withTitle: "暂停轮询 1 小时 / Pause 1h", action: #selector(menuPause1h), keyEquivalent: "")
        menu.addItem(withTitle: "恢复轮询 / Resume", action: #selector(menuResume), keyEquivalent: "")
        menu.addItem(NSMenuItem.separator())
        menu.addItem(withTitle: "偏好设置… / Preferences…", action: #selector(menuPrefs), keyEquivalent: ",")
        menu.addItem(NSMenuItem.separator())
        menu.addItem(withTitle: "退出 Moni / Quit", action: #selector(menuQuit), keyEquivalent: "q")
        statusItem.menu = menu
        sender.performClick(nil)
        statusItem.menu = nil
    }

    @objc private func menuRefresh() { postBackend(path: "/api/refresh", body: [:]) }
    @objc private func menuPause1h() { postBackend(path: "/api/system/lifecycle", body: ["event": "pause_1h"]) }
    @objc private func menuResume() { postBackend(path: "/api/system/lifecycle", body: ["event": "resume"]) }
    @objc private func menuPrefs() {
        if let btn = statusItem.button, !popover.isShown { togglePopover(btn) }
        webView.evaluateJavaScript("window.__MONI_NATIVE_DISPATCH__?.({type:'open_settings'})")
    }
    @objc private func menuQuit() { NSApp.terminate(nil) }

    private func observeSystemLifecycle() {
        let ws = NSWorkspace.shared.notificationCenter
        ws.addObserver(forName: NSWorkspace.willSleepNotification, object: nil, queue: .main) { [weak self] _ in
            self?.postBackend(path: "/api/system/lifecycle", body: ["event": "sleep"])
        }
        ws.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in
            self?.postBackend(path: "/api/system/lifecycle", body: ["event": "wake"])
        }

        let mon = NWPathMonitor()
        mon.pathUpdateHandler = { [weak self] path in
            let ev = (path.status == .satisfied) ? "network_online" : "network_offline"
            self?.postBackend(path: "/api/system/lifecycle", body: ["event": ev])
        }
        mon.start(queue: monitorQueue)
        pathMonitor = mon
    }

    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let dict = message.body as? [String: Any],
              let action = dict["action"] as? String else { return }
        switch action {
        case "set_hide_dock":
            let hide = (dict["value"] as? Bool) ?? true
            NSApp.setActivationPolicy(hide ? .accessory : .regular)
        case "open_terminal":
            if let cmd = dict["ssh_command"] as? String {
                let script = "tell application \"Terminal\" to do script \"\(cmd.replacingOccurrences(of: "\"", with: "\\\""))\"\ntell application \"Terminal\" to activate"
                NSAppleScript(source: script)?.executeAndReturnError(nil)
            }
        case "quit":
            NSApp.terminate(nil)
        default:
            break
        }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler completionHandler: @escaping () -> Void) {
        if let btn = statusItem.button, !popover.isShown { togglePopover(btn) }
        let userInfo = response.notification.request.content.userInfo
        let hostId = (userInfo["host_id"] as? String) ?? ""
        let taskId = (userInfo["task_id"] as? String) ?? ""
        webView.evaluateJavaScript("window.__MONI_NATIVE_DISPATCH__?.({type:'focus_target',host_id:'\(hostId)',task_id:'\(taskId)'})")
        completionHandler()
    }

    private func postBackend(path: String, body: [String: Any]) {
        guard let url = URL(string: "http://127.0.0.1:\(daemonPort)\(path)"),
              let data = try? JSONSerialization.data(withJSONObject: body) else { return }
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.setValue("http://127.0.0.1:\(daemonPort)", forHTTPHeaderField: "Origin")
        req.httpBody = data
        URLSession.shared.dataTask(with: req).resume()
    }
}

let app = NSApplication.shared
let delegate = MoniAppDelegate()
app.delegate = delegate
app.setActivationPolicy(.accessory)
app.run()
#endif
