import UIKit
import WebKit

/// Controlador principal: WKWebView em tela cheia + pontes nativas (HTTP, persistência, tela ativa).
final class TraderBotViewController: UIViewController, WKNavigationDelegate, WKUIDelegate,
                                     WKScriptMessageHandler, UIScrollViewDelegate {

    private var webView: WKWebView!
    private let storeKey = "trader_bot_state_v1"
    private var keepAwakeRequested = false

    /// Somente estes hosts podem ser acessados pelo proxy nativo.
    private let allowedHosts: Set<String> = [
        "lite-api.jup.ag",
        "api.jup.ag",
        "quote-api.jup.ag",
        "api.geckoterminal.com",
        "api.dexscreener.com"
    ]

    private lazy var session: URLSession = {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 15
        cfg.timeoutIntervalForResource = 25
        cfg.requestCachePolicy = .reloadIgnoringLocalCacheData
        cfg.httpAdditionalHeaders = [
            "Accept": "application/json",
            "User-Agent": "TraderBot-iOS/1.0"
        ]
        return URLSession(configuration: cfg)
    }()

    override var preferredStatusBarStyle: UIStatusBarStyle { .lightContent }
    override var prefersStatusBarHidden: Bool { false }
    override var supportedInterfaceOrientations: UIInterfaceOrientationMask { .portrait }

    override func loadView() {
        let container = UIView(frame: UIScreen.main.bounds)
        container.backgroundColor = AppDelegate.pitchBlack

        let config = WKWebViewConfiguration()
        config.websiteDataStore = .default()
        config.allowsInlineMediaPlayback = true
        let ucc = WKUserContentController()
        ucc.add(WeakScriptMessageHandler(self), name: "nativeFetch")
        ucc.add(WeakScriptMessageHandler(self), name: "nativeStore")
        ucc.add(WeakScriptMessageHandler(self), name: "nativeKeepAwake")
        config.userContentController = ucc

        let wv = WKWebView(frame: container.bounds, configuration: config)
        wv.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        wv.backgroundColor = AppDelegate.pitchBlack
        wv.isOpaque = false
        wv.scrollView.backgroundColor = AppDelegate.pitchBlack
        wv.navigationDelegate = self
        wv.uiDelegate = self
        wv.scrollView.delegate = self
        wv.scrollView.bounces = false
        wv.scrollView.alwaysBounceVertical = false
        wv.scrollView.alwaysBounceHorizontal = false
        wv.scrollView.showsHorizontalScrollIndicator = false
        wv.scrollView.contentInsetAdjustmentBehavior = .never
        wv.scrollView.pinchGestureRecognizer?.isEnabled = false
        wv.scrollView.minimumZoomScale = 1.0
        wv.scrollView.maximumZoomScale = 1.0
        wv.allowsBackForwardNavigationGestures = false
        if #available(iOS 16.4, *) {
            wv.isInspectable = false
        }
        container.addSubview(wv)
        webView = wv
        view = container
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        setNeedsStatusBarAppearanceUpdate()
        loadApp()
    }

    private func loadApp() {
        guard let url = Bundle.main.url(forResource: "index", withExtension: "html") else {
            showFallback("index.html não encontrado no app.")
            return
        }
        webView.loadFileURL(url, allowingReadAccessTo: url.deletingLastPathComponent())
    }

    private func showFallback(_ message: String) {
        let label = UILabel()
        label.text = "Trader Bot\n" + message
        label.numberOfLines = 0
        label.textAlignment = .center
        label.textColor = .white
        label.frame = view.bounds
        label.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(label)
    }

    // MARK: - Tela ativa

    func restoreKeepAwakeIfNeeded() {
        UIApplication.shared.isIdleTimerDisabled = keepAwakeRequested
    }

    // MARK: - Zoom bloqueado

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { nil }

    func scrollViewWillBeginZooming(_ scrollView: UIScrollView, with view: UIView?) {
        scrollView.pinchGestureRecognizer?.isEnabled = false
    }

    // MARK: - Navegação (só o arquivo local; links externos não abrem nada)

    func webView(_ webView: WKWebView,
                 decidePolicyFor navigationAction: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        if let url = navigationAction.request.url, url.isFileURL {
            decisionHandler(.allow)
        } else {
            decisionHandler(.cancel)
        }
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        loadApp()
    }

    // MARK: - Mensagens do JavaScript

    func userContentController(_ userContentController: WKUserContentController,
                               didReceive message: WKScriptMessage) {
        guard let body = message.body as? [String: Any] else { return }
        switch message.name {
        case "nativeFetch":
            handleFetch(body)
        case "nativeStore":
            handleStore(body)
        case "nativeKeepAwake":
            let enabled = (body["enabled"] as? Bool) ?? false
            keepAwakeRequested = enabled
            DispatchQueue.main.async {
                UIApplication.shared.isIdleTimerDisabled = enabled && UIApplication.shared.applicationState == .active
            }
        default:
            break
        }
    }

    private func handleFetch(_ body: [String: Any]) {
        guard let id = body["id"] as? String else { return }
        guard let urlString = body["url"] as? String,
              let url = URL(string: urlString),
              url.scheme?.lowercased() == "https",
              let host = url.host?.lowercased(),
              allowedHosts.contains(host) else {
            resolve(id: id, ok: false, value: "URL não permitida")
            return
        }
        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        session.dataTask(with: request) { [weak self] data, response, error in
            guard let self = self else { return }
            if let error = error {
                self.resolve(id: id, ok: false, value: error.localizedDescription)
                return
            }
            let status = (response as? HTTPURLResponse)?.statusCode ?? 0
            let text = data.flatMap { String(data: $0, encoding: .utf8) } ?? ""
            self.resolve(id: id, ok: true, value: ["status": status, "body": text])
        }.resume()
    }

    private func handleStore(_ body: [String: Any]) {
        guard let id = body["id"] as? String else { return }
        let op = (body["op"] as? String) ?? ""
        let key = (body["key"] as? String) ?? storeKey
        guard key == storeKey else {
            resolve(id: id, ok: false, value: "chave não permitida")
            return
        }
        switch op {
        case "load":
            let value = UserDefaults.standard.string(forKey: storeKey)
            resolve(id: id, ok: true, value: ["value": value as Any? ?? NSNull()])
        case "save":
            if let value = body["value"] as? String {
                UserDefaults.standard.set(value, forKey: storeKey)
                resolve(id: id, ok: true, value: ["saved": true])
            } else {
                resolve(id: id, ok: false, value: "valor inválido")
            }
        case "clear":
            UserDefaults.standard.removeObject(forKey: storeKey)
            resolve(id: id, ok: true, value: ["cleared": true])
        default:
            resolve(id: id, ok: false, value: "operação inválida")
        }
    }

    /// Resolve a Promise do JS chamando window.__nativeResolve(id, ok, value).
    private func resolve(id: String, ok: Bool, value: Any) {
        let idJSON = Self.jsonLiteral(id)
        let valueJSON = Self.jsonLiteral(value)
        let js = "window.__nativeResolve && window.__nativeResolve(\(idJSON), \(ok ? "true" : "false"), \(valueJSON));"
        DispatchQueue.main.async { [weak self] in
            self?.webView.evaluateJavaScript(js, completionHandler: nil)
        }
    }

    private static func jsonLiteral(_ value: Any) -> String {
        if JSONSerialization.isValidJSONObject(value) || value is String || value is NSNumber || value is NSNull {
            if let data = try? JSONSerialization.data(withJSONObject: value, options: [.fragmentsAllowed]),
               let str = String(data: data, encoding: .utf8) {
                return str
            }
        }
        return "null"
    }
}

/// Evita ciclo de retenção entre WKUserContentController e o controlador.
final class WeakScriptMessageHandler: NSObject, WKScriptMessageHandler {
    private weak var target: WKScriptMessageHandler?
    init(_ target: WKScriptMessageHandler) { self.target = target }
    func userContentController(_ userContentController: WKUserContentController,
                               didReceive message: WKScriptMessage) {
        target?.userContentController(userContentController, didReceive: message)
    }
}
