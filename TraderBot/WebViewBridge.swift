import Foundation
import UIKit
import WebKit

/// Controlador principal: WKWebView em tela cheia + pontes nativas (HTTP, persistência, tela ativa, atualização OTA).
final class TraderBotViewController: UIViewController, WKNavigationDelegate, WKUIDelegate,
                                     WKScriptMessageHandler, UIScrollViewDelegate {

    private var webView: WKWebView!
    private let storeKey = "trader_bot_state_v1"
    private var keepAwakeRequested = false

    // MARK: - OTA (atualização do index.html sem reinstalar o .ipa)

    private let otaFileName = "index_ota.html"
    private let otaVersionKey = "trader_bot_ota_version_v1"
    private let manifestURLString = "https://raw.githubusercontent.com/vitoraugusto041910/trader-bot-ios/main/version.json"
    private let defaultIOSHTMLURL = "https://raw.githubusercontent.com/vitoraugusto041910/trader-bot-ios/main/TraderBot/Resources/index.html"
    private let allowedUpdateHosts: Set<String> = ["raw.githubusercontent.com", "github.com"]
    /// true enquanto a página carregada veio do arquivo OTA (para fallback se falhar).
    private var loadedFromOTA = false
    private var updateInProgress = false

    /// Somente estes hosts podem ser acessados pelo proxy nativo.
    private let allowedHosts: Set<String> = [
        "lite-api.jup.ag",
        "api.jup.ag",
        "quote-api.jup.ag",
        "api.geckoterminal.com",
        "api.dexscreener.com",
        "api.rugcheck.xyz",
        "nfs.faireconomy.media",
        "www.okx.com",
        "api.kraken.com",
        "forex-data-feed.swissquote.com",
        "www.coindesk.com",
        "cointelegraph.com",
        "www.theblock.co",
        "decrypt.co",
        "status.solana.com",
        "blockworks.com",
        "blockworks.co",
        "rekt.news",
        "cryptopanic.com"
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

    private lazy var updateSession: URLSession = {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 20
        cfg.timeoutIntervalForResource = 60
        cfg.requestCachePolicy = .reloadIgnoringLocalAndRemoteCacheData
        cfg.urlCache = nil
        cfg.httpAdditionalHeaders = ["User-Agent": "TraderBot-iOS-Updater/2.1"]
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
        config.mediaTypesRequiringUserActionForPlayback = []
        let ucc = WKUserContentController()
        ucc.add(WeakScriptMessageHandler(self), name: "nativeFetch")
        ucc.add(WeakScriptMessageHandler(self), name: "nativeStore")
        ucc.add(WeakScriptMessageHandler(self), name: "nativeKeepAwake")
        ucc.add(WeakScriptMessageHandler(self), name: "checkAndApplyUpdate")
        // v3.3.0: modo "🌙 Segundo plano" + notificações locais de operações
        ucc.add(WeakScriptMessageHandler(self), name: "setBackgroundMode")
        ucc.add(WeakScriptMessageHandler(self), name: "notifyTrade")
        // v4.5.0: Capital.com direto no iPhone (URLSession + Keychain).
        ucc.add(WeakScriptMessageHandler(self), name: "capitalBridge")
        ucc.add(WeakScriptMessageHandler(self), name: "phantomBridge")
        // v4.7.0: ponte genérica. As pontes antigas continuam registradas.
        ucc.add(WeakScriptMessageHandler(self), name: "nativeBridge")
        // Avisa o JS que este .ipa tem suporte nativo ao segundo plano (o botão só aparece com este sinal).
        let bgSupport = WKUserScript(source: "window.__TRADERBOT_BG_SUPPORTED = true;",
                                     injectionTime: .atDocumentStart,
                                     forMainFrameOnly: true)
        ucc.addUserScript(bgSupport)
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

    // MARK: - Carregamento (OTA válido tem prioridade; senão, o index.html embutido)

    private func loadApp() {
        if let ota = validOTAURL() {
            loadedFromOTA = true
            webView.loadFileURL(ota, allowingReadAccessTo: ota.deletingLastPathComponent())
            return
        }
        loadBundled()
    }

    private func loadBundled() {
        loadedFromOTA = false
        guard let url = Bundle.main.url(forResource: "index", withExtension: "html") else {
            showFallback("index.html não encontrado no app.")
            return
        }
        webView.loadFileURL(url, allowingReadAccessTo: url.deletingLastPathComponent())
    }

    /// Se o arquivo OTA falhar ao carregar, apaga e volta para o index.html embutido (o app nunca "bricar").
    private func fallbackFromOTAIfNeeded() {
        guard loadedFromOTA else { return }
        removeOTA()
        loadBundled()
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

    /// Avisa o JS que o app voltou do segundo plano, para ressincronizar a Capital.com.
    func notifyAppResumed() {
        DispatchQueue.main.async { [weak self] in
            self?.webView.evaluateJavaScript("window.__onAppResume && window.__onAppResume();", completionHandler: nil)
            let summary = BackgroundKeeper.shared.heartbeatSummary()
            let beats = summary["beats"] as? Int ?? 0
            let age = summary["last_age_s"] as? Double ?? -1
            let playing = (summary["playing"] as? Bool) == true
            let js = "window.__bgReport && window.__bgReport(\(beats), \(age), \(playing ? "true" : "false"));"
            self?.webView.evaluateJavaScript(js, completionHandler: nil)
        }
    }

    func handlePhantomRedirect(_ url: URL) {
        PhantomWallet.shared.handleRedirect(url)
        deliverNativeURL(url)
    }

    /// Entrega qualquer URL de retorno ao HTML, sem substituir o tratamento da Phantom.
    func deliverNativeURL(_ url: URL) {
        let literal = Self.jsonLiteral(url.absoluteString)
        DispatchQueue.main.async { [weak self] in
            self?.webView.evaluateJavaScript("window.__onNativeURL && window.__onNativeURL(\(literal));", completionHandler: nil)
        }
    }

    private func handleNativeBridge(_ body: [String: Any]) {
        guard let id = body["id"] as? String else { return }
        Task {
            do {
                let value = try await NativeBridge.handle(body)
                self.resolve(id: id, ok: true, value: value)
            } catch {
                self.resolve(id: id, ok: false, value: error.localizedDescription)
            }
        }
    }

    private func handlePhantom(_ body: [String: Any]) {
        guard let id = body["id"] as? String else { return }
        let action = (body["action"] as? String) ?? ""
        Task {
            do {
                let value = try await self.runPhantom(action: action, body: body)
                self.resolve(id: id, ok: true, value: value)
            } catch {
                self.resolve(id: id, ok: false, value: error.localizedDescription)
            }
        }
    }

    private func runPhantom(action: String, body: [String: Any]) async throws -> Any {
        let wallet = PhantomWallet.shared
        switch action {
        case "status":
            return wallet.publicStatus()
        case "save":
            wallet.saveSettings(body)
            return wallet.publicStatus()
        case "import":
            return try wallet.importDedicated((body["secret"] as? String) ?? "")
        case "remove":
            wallet.removeWallet()
            return wallet.publicStatus()
        case "connect":
            let url = try wallet.connectURL()
            await MainActor.run {
                if let link = URL(string: url) { UIApplication.shared.open(link) }
            }
            return try await wallet.waitForRedirect()
        case "balances":
            return try await wallet.balances()
        case "buildSwap":
            let input = (body["input_mint"] as? String) ?? ""
            let output = (body["output_mint"] as? String) ?? ""
            var amount = Int(CapitalClient.number(body["amount"]) ?? 0)
            if amount <= 0 { amount = try await wallet.rawTokenAmount(mint: input) }
            return try await wallet.buildSwap(inputMint: input, outputMint: output, amount: amount)
        case "approveSwap":
            let inputMint = (body["input_mint"] as? String) ?? ""
            var amount = Int(CapitalClient.number(body["amount"]) ?? 0)
            if amount <= 0 { amount = try await wallet.rawTokenAmount(mint: inputMint) }
            let built = try await wallet.buildSwap(
                inputMint: inputMint,
                outputMint: (body["output_mint"] as? String) ?? "",
                amount: amount
            )
            let raw = Data(base64Encoded: (built["swap_transaction"] as? String) ?? "") ?? Data()
            let url = try wallet.signURL(transactionB58: Base58.encode(raw))
            await MainActor.run {
                if let link = URL(string: url) { UIApplication.shared.open(link) }
            }
            let signed = try await wallet.waitForRedirect()
            let signedTx = (signed["transaction"] as? String) ?? ""
            let signedRaw = try Base58.decode(signedTx)
            let signature = try await wallet.sendRaw(transactionB64: signedRaw.base64EncodedString())
            return ["signature": signature, "out_amount": built["out_amount"] ?? "", "in_amount": built["in_amount"] ?? ""]
        case "pumpSwap":
            let mint = (body["mint"] as? String) ?? ""
            let side = (body["side"] as? String) ?? "buy"
            let amountSOL = CapitalClient.number(body["amount_sol"]) ?? 0
            let slippageBps = Int(CapitalClient.number(body["slippage_bps"]) ?? 300)
            let priorityFeeSOL = CapitalClient.number(body["priority_fee_sol"]) ?? 0.0001
            let pool = (body["pool"] as? String) ?? "auto"
            let raw = try await wallet.buildPumpTransaction(mint: mint, action: side, amountSOL: amountSOL, slippageBps: slippageBps, priorityFeeSOL: priorityFeeSOL, pool: pool)
            let url = try wallet.signURL(transactionB58: Base58.encode(raw))
            let approval = Task { try await wallet.waitForRedirect() }
            await Task.yield()
            await MainActor.run {
                if let link = URL(string: url) { UIApplication.shared.open(link) }
            }
            let signed = try await approval.value
            let signedTx = (signed["transaction"] as? String) ?? ""
            let signedRaw = try Base58.decode(signedTx)
            let signature = try await wallet.sendRaw(transactionB64: signedRaw.base64EncodedString())
            return ["signature": signature]
        case "autoSwap":
            let inputMint = (body["input_mint"] as? String) ?? ""
            var amount = Int(CapitalClient.number(body["amount"]) ?? 0)
            if amount <= 0 { amount = try await wallet.rawTokenAmount(mint: inputMint) }
            let built = try await wallet.buildSwap(
                inputMint: inputMint,
                outputMint: (body["output_mint"] as? String) ?? "",
                amount: amount
            )
            let signed = try wallet.signDedicated(transactionB64: (built["swap_transaction"] as? String) ?? "")
            let signature = try await wallet.sendRaw(transactionB64: signed)
            return ["signature": signature, "out_amount": built["out_amount"] ?? "", "in_amount": built["in_amount"] ?? ""]
        case "sellCheck":
            let mint = (body["mint"] as? String) ?? ""
            let amount = Int(CapitalClient.number(body["amount"]) ?? 1)
            return ["ok": try await wallet.sellRouteOK(mint: mint, amount: amount)]
        default:
            throw NSError(domain: "PhantomWallet", code: 2, userInfo: [NSLocalizedDescriptionKey: "ação Phantom desconhecida"])
        }
    }

    private func handleCapital(_ body: [String: Any]) {
        guard let id = body["id"] as? String else { return }
        let action = (body["action"] as? String) ?? ""
        Task {
            do {
                let value = try await self.runCapital(action: action, body: body)
                self.resolve(id: id, ok: true, value: value)
            } catch {
                self.resolve(id: id, ok: false, value: error.localizedDescription)
            }
        }
    }

    private func runCapital(action: String, body: [String: Any]) async throws -> Any {
        let client = CapitalClient.shared
        switch action {
        case "status":
            return client.publicStatus()
        case "save":
            try client.saveConfig(body)
            return client.publicStatus()
        case "test":
            return try await client.testConnection()
        case "accounts":
            var out = client.publicStatus()
            out.merge(try await client.accounts()) { _, new in new }
            return out
        case "market":
            return try await client.market(epic: body["epic"] as? String)
        case "candles":
            let tf = (body["tf"] as? String) ?? "15m"
            let limit = Int(CapitalClient.number(body["limit"]) ?? 100)
            return try await client.candles(tf: tf, limit: limit, epic: body["epic"] as? String)
        case "size":
            let price = CapitalClient.number(body["price"]) ?? 0
            return ["size": try await client.orderSize(price: price, epic: body["epic"] as? String)]
        case "open":
            let side = (body["side"] as? String) ?? "LONG"
            let size = CapitalClient.number(body["size"]) ?? 0
            let stop = CapitalClient.number(body["stop"]) ?? 0
            let profit = CapitalClient.number(body["profit"]) ?? 0
            return try await client.openPosition(side: side, size: size, stop: stop, profit: profit, epic: body["epic"] as? String)
        case "stops":
            let deal = (body["deal_id"] as? String) ?? ""
            try await client.updateStops(dealID: deal, stop: CapitalClient.number(body["stop"]) ?? 0, profit: CapitalClient.number(body["profit"]) ?? 0)
            return ["ok": true]
        case "close":
            return try await client.closePosition(dealID: (body["deal_id"] as? String) ?? "")
        case "positions":
            return try await client.listPositions()
        default:
            throw NSError(domain: "CapitalClient", code: 2, userInfo: [NSLocalizedDescriptionKey: "ação Capital.com desconhecida"])
        }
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

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        fallbackFromOTAIfNeeded()
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        fallbackFromOTAIfNeeded()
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
        case "checkAndApplyUpdate":
            handleUpdate(body)
        case "setBackgroundMode":
            handleBackgroundMode(body)
        case "notifyTrade":
            handleNotifyTrade(body)
        case "capitalBridge":
            handleCapital(body)
        case "phantomBridge":
            handlePhantom(body)
        case "nativeBridge":
            handleNativeBridge(body)
        default:
            break
        }
    }

    // MARK: - v3.3.0: segundo plano + notificações

    /// Lê um Bool vindo do JS (aceita Bool/NSNumber ou "1"/"true").
    private static func boolValue(_ v: Any?) -> Bool {
        if let b = v as? Bool { return b }
        if let n = v as? NSNumber { return n.boolValue }
        if let s = v as? String { return s == "1" || s.lowercased() == "true" }
        return false
    }

    /// setBackgroundMode: { id?, enabled: Bool, userInitiated?: Bool }
    /// Liga/desliga o BackgroundKeeper, responde via __nativeResolve (se houver id) e
    /// sempre chama window.__onBgModeChanged(enabled, errMsg) para manter a UI em sincronia.
    private func handleBackgroundMode(_ body: [String: Any]) {
        let id = body["id"] as? String
        let enabled = Self.boolValue(body["enabled"])
        let userInitiated = Self.boolValue(body["userInitiated"])
        DispatchQueue.main.async { [weak self] in
            guard let self = self else { return }
            var err: String? = nil
            if enabled {
                BackgroundKeeper.shared.onHeartbeat = { [weak self] in
                    self?.webView.evaluateJavaScript("window.__bgTick && window.__bgTick();", completionHandler: nil)
                }
                err = BackgroundKeeper.shared.start()
                if err == nil && !BackgroundKeeper.shared.audioPlaying() {
                    err = "O áudio de segundo plano não está tocando"
                    BackgroundKeeper.shared.stop()
                }
                if err == nil && userInitiated {
                    BackgroundKeeper.shared.requestNotificationAuthorization()
                }
            } else {
                BackgroundKeeper.shared.stop()
            }
            let nowOn = enabled && err == nil && BackgroundKeeper.shared.audioPlaying()
            if let id = id {
                var payload = BackgroundKeeper.shared.heartbeatSummary()
                payload["enabled"] = nowOn
                payload["error"] = err as Any? ?? NSNull()
                self.resolve(id: id, ok: true, value: payload)
            }
            self.notifyBgModeChanged(enabled: nowOn, error: err)
        }
    }

    private func notifyBgModeChanged(enabled: Bool, error: String?) {
        let js = "window.__onBgModeChanged && window.__onBgModeChanged(\(enabled ? "true" : "false"), \(Self.jsonLiteral(error as Any? ?? NSNull())));"
        DispatchQueue.main.async { [weak self] in
            self?.webView.evaluateJavaScript(js, completionHandler: nil)
        }
    }

    /// notifyTrade: { id?, title: String, body: String } — notificação local imediata.
    private func handleNotifyTrade(_ body: [String: Any]) {
        let title = (body["title"] as? String) ?? "Trader Bot"
        let text = (body["body"] as? String) ?? ""
        BackgroundKeeper.shared.sendNotification(title: title, body: text)
        if let id = body["id"] as? String {
            resolve(id: id, ok: true, value: ["sent": true])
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

    // MARK: - Atualização OTA

    private struct RemoteManifest {
        let version: String
        let notes: String
        let htmlURL: String
    }

    private func otaDirectory() -> URL? {
        guard let dir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else {
            return nil
        }
        if !FileManager.default.fileExists(atPath: dir.path) {
            try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true, attributes: nil)
        }
        return dir
    }

    private func otaFileURL() -> URL? {
        return otaDirectory()?.appendingPathComponent(otaFileName)
    }

    /// Retorna a URL do OTA somente se ele for válido e não for mais antigo que o index.html embutido
    /// (caso o usuário reinstale um .ipa mais novo pelo Sideloadly).
    private func validOTAURL() -> URL? {
        guard let url = otaFileURL(),
              let data = try? Data(contentsOf: url),
              !data.isEmpty,
              let text = String(data: data, encoding: .utf8),
              text.contains("Trader Bot"),
              text.contains("</html>") else {
            return nil
        }
        if let bundled = bundledVersion(),
           let otaVersion = UserDefaults.standard.string(forKey: otaVersionKey),
           Self.compareVersions(otaVersion, bundled) < 0 {
            removeOTA()
            return nil
        }
        return url
    }

    private func removeOTA() {
        if let url = otaFileURL() {
            try? FileManager.default.removeItem(at: url)
        }
        UserDefaults.standard.removeObject(forKey: otaVersionKey)
    }

    private func bundledVersion() -> String? {
        guard let url = Bundle.main.url(forResource: "index", withExtension: "html"),
              let text = try? String(contentsOf: url, encoding: .utf8) else { return nil }
        return Self.extractAppVersion(from: text)
    }

    static func extractAppVersion(from html: String) -> String? {
        guard let regex = try? NSRegularExpression(pattern: "APP_VERSION\\s*=\\s*[\"']([0-9]+(\\.[0-9]+)*)[\"']") else {
            return nil
        }
        let range = NSRange(html.startIndex..<html.endIndex, in: html)
        guard let match = regex.firstMatch(in: html, options: [], range: range),
              match.numberOfRanges > 1,
              let r = Range(match.range(at: 1), in: html) else { return nil }
        return String(html[r])
    }

    /// Compara versões "x.y.z" numericamente: -1 se a < b, 0 se iguais, 1 se a > b.
    static func compareVersions(_ a: String, _ b: String) -> Int {
        func parts(_ s: String) -> [Int] {
            return s.trimmingCharacters(in: .whitespacesAndNewlines)
                .replacingOccurrences(of: "v", with: "")
                .split(separator: ".")
                .map { Int($0) ?? 0 }
        }
        let pa = parts(a)
        let pb = parts(b)
        for i in 0..<max(pa.count, pb.count) {
            let x = i < pa.count ? pa[i] : 0
            let y = i < pb.count ? pb[i] : 0
            if x < y { return -1 }
            if x > y { return 1 }
        }
        return 0
    }

    private func cacheBusted(_ base: String) -> URL? {
        let sep = base.contains("?") ? "&" : "?"
        let ts = Int(Date().timeIntervalSince1970 * 1000)
        return URL(string: base + sep + "t=" + String(ts))
    }

    private func fetchNoCache(_ url: URL, completion: @escaping (Data?, Int, Error?) -> Void) {
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalAndRemoteCacheData, timeoutInterval: 20)
        request.httpMethod = "GET"
        updateSession.dataTask(with: request) { data, response, error in
            let status = (response as? HTTPURLResponse)?.statusCode ?? 0
            completion(data, status, error)
        }.resume()
    }

    private func handleUpdate(_ body: [String: Any]) {
        guard let id = body["id"] as? String else { return }
        let current = (body["currentVersion"] as? String) ?? ""
        let apply = (body["apply"] as? Bool) ?? false
        let force = (body["force"] as? Bool) ?? false

        if apply && updateInProgress {
            resolve(id: id, ok: true, value: ["ok": false, "updated": false, "currentVersion": current,
                                              "message": "Atualização já em andamento"])
            return
        }
        guard let manifestURL = cacheBusted(manifestURLString) else {
            resolve(id: id, ok: false, value: "URL inválida")
            return
        }
        if apply { updateInProgress = true }

        fetchNoCache(manifestURL) { [weak self] data, status, error in
            guard let self = self else { return }
            guard error == nil, status == 200, let data = data,
                  let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any],
                  let remote = obj["version"] as? String, !remote.isEmpty else {
                if apply { self.updateInProgress = false }
                let msg = (error != nil) ? "⚠ Sem conexão para atualizar" : "⚠ Não foi possível ler version.json (HTTP \(status))"
                self.resolve(id: id, ok: true, value: ["ok": false, "updated": false, "currentVersion": current,
                                                       "networkError": error != nil, "message": msg])
                return
            }
            let notes = (obj["notes"] as? String) ?? ""
            var htmlURLString = (obj["ios_html_url"] as? String) ?? self.defaultIOSHTMLURL
            if let u = URL(string: htmlURLString), u.scheme?.lowercased() == "https",
               let h = u.host?.lowercased(), self.allowedUpdateHosts.contains(h) {
                // ok
            } else {
                htmlURLString = self.defaultIOSHTMLURL
            }
            let manifest = RemoteManifest(version: remote, notes: notes, htmlURL: htmlURLString)
            let cmp = Self.compareVersions(remote, current)
            let hasUpdate = cmp > 0
            let differs = cmp != 0

            if !apply {
                self.resolve(id: id, ok: true, value: ["ok": true, "updated": false, "hasUpdate": hasUpdate,
                                                       "differs": differs, "currentVersion": current,
                                                       "remoteVersion": remote, "notes": notes,
                                                       "message": hasUpdate ? "Nova versão v\(remote) disponível" : "✓ Atualizado (v\(current))"])
                return
            }

            // Clique do usuário: instala se o remoto for diferente (ou mais novo), ou se force = true.
            let shouldInstall = force || (apply && differs)
            if !shouldInstall {
                self.updateInProgress = false
                self.resolve(id: id, ok: true, value: ["ok": true, "updated": false, "hasUpdate": false,
                                                       "currentVersion": current, "remoteVersion": remote, "notes": notes,
                                                       "message": "✓ Atualizado (v\(current))"])
                return
            }
            self.downloadAndInstall(id: id, current: current, manifest: manifest)
        }
    }

    private func downloadAndInstall(id: String, current: String, manifest: RemoteManifest) {
        guard let url = cacheBusted(manifest.htmlURL) else {
            updateInProgress = false
            resolve(id: id, ok: true, value: ["ok": false, "updated": false, "currentVersion": current,
                                              "remoteVersion": manifest.version, "message": "URL de atualização inválida"])
            return
        }
        fetchNoCache(url) { [weak self] data, status, error in
            guard let self = self else { return }
            defer { self.updateInProgress = false }
            guard error == nil, status == 200, let data = data else {
                let msg = (error != nil) ? "⚠ Sem conexão para atualizar" : "⚠ Falha ao baixar a atualização (HTTP \(status))"
                self.resolve(id: id, ok: true, value: ["ok": false, "updated": false, "currentVersion": current,
                                                       "remoteVersion": manifest.version, "message": msg])
                return
            }
            guard let html = String(data: data, encoding: .utf8),
                  data.count > 10 * 1024,
                  html.lowercased().contains("<!doctype html"),
                  html.contains("</html>"),
                  html.contains("Trader Bot"),
                  html.contains("APP_VERSION") else {
                self.resolve(id: id, ok: true, value: ["ok": false, "updated": false, "currentVersion": current,
                                                       "remoteVersion": manifest.version,
                                                       "message": "⚠ Arquivo de atualização inválido — nada foi alterado"])
                return
            }
            if let fileVersion = Self.extractAppVersion(from: html), fileVersion != manifest.version {
                // O GitHub ainda está servindo uma cópia antiga em cache: tenta de novo no próximo clique.
                self.resolve(id: id, ok: true, value: ["ok": false, "updated": false, "currentVersion": current,
                                                       "remoteVersion": manifest.version,
                                                       "message": "⚠ Atualização ainda propagando no GitHub — tente em 1 minuto"])
                return
            }
            guard let target = self.otaFileURL() else {
                self.resolve(id: id, ok: true, value: ["ok": false, "updated": false, "currentVersion": current,
                                                       "remoteVersion": manifest.version,
                                                       "message": "⚠ Não foi possível salvar a atualização"])
                return
            }
            do {
                try data.write(to: target, options: [.atomic])
            } catch {
                self.resolve(id: id, ok: true, value: ["ok": false, "updated": false, "currentVersion": current,
                                                       "remoteVersion": manifest.version,
                                                       "message": "⚠ Erro ao salvar: \(error.localizedDescription)"])
                return
            }
            UserDefaults.standard.set(manifest.version, forKey: self.otaVersionKey)
            self.resolve(id: id, ok: true, value: ["ok": true, "updated": true, "currentVersion": current,
                                                   "remoteVersion": manifest.version, "notes": manifest.notes,
                                                   "message": "⬇ Baixando v\(manifest.version)..." ])
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.6) { [weak self] in
                guard let self = self else { return }
                self.loadedFromOTA = true
                self.webView.loadFileURL(target, allowingReadAccessTo: target.deletingLastPathComponent())
            }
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
