import Foundation
import Security

/// Cliente nativo da Capital.com. As credenciais ficam no Keychain; a sessão (CST / X-SECURITY-TOKEN) fica só em memória.
final class CapitalClient {
    static let shared = CapitalClient()

    private let keychainService = "com.vitor.traderbot.capital"
    private let sessionTTL: TimeInterval = 8 * 60
    private let lock = NSLock()

    private var apiKey = ""
    private var identifier = ""
    private var password = ""
    private var demo = true
    private var epic = "GOLD"
    private var liveEnabled = false
    private var marginPct = 5.0

    private var cst = ""
    private var security = ""
    private var sessionAt = Date.distantPast
    private var accountID = ""

    private lazy var session: URLSession = {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 15
        cfg.timeoutIntervalForResource = 25
        cfg.requestCachePolicy = .reloadIgnoringLocalCacheData
        cfg.httpAdditionalHeaders = [
            "Accept": "application/json",
            "User-Agent": "TraderBot-iOS/4.5"
        ]
        return URLSession(configuration: cfg)
    }()

    private init() {
        loadKeychain()
    }

    var baseURL: String {
        demo ? "https://demo-api-capital.backend-capital.com" : "https://api-capital.backend-capital.com"
    }

    func publicStatus() -> [String: Any] {
        lock.lock()
        defer { lock.unlock() }
        return [
            "configured": !apiKey.isEmpty && !identifier.isEmpty && !password.isEmpty,
            "has_api_key": !apiKey.isEmpty,
            "has_identifier": !identifier.isEmpty,
            "has_password": !password.isEmpty,
            "api_key_masked": mask(apiKey),
            "identifier_masked": maskIdentifier(identifier),
            "demo": demo,
            "epic": epic,
            "live_enabled": liveEnabled,
            "margin_pct": marginPct,
            "connected": !cst.isEmpty && !security.isEmpty
        ]
    }

    /// Salva no Keychain. Campos vazios mantêm o valor já guardado (a UI só reenvia o que o usuário digitou).
    func saveConfig(_ body: [String: Any]) throws {
        lock.lock()
        if let v = body["api_key"] as? String, !v.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            apiKey = v.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        if let v = body["identifier"] as? String, !v.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            identifier = v.trimmingCharacters(in: .whitespacesAndNewlines)
        }
        if let v = body["password"] as? String, !v.isEmpty {
            password = v
        }
        if let v = body["epic"] as? String, !v.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            epic = v.trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        }
        if body["demo"] != nil { demo = Self.boolValue(body["demo"]) }
        if body["live_enabled"] != nil { liveEnabled = Self.boolValue(body["live_enabled"]) }
        if let n = Self.number(body["margin_pct"]), n >= 1, n <= 100 { marginPct = n }
        cst = ""
        security = ""
        sessionAt = .distantPast
        accountID = ""
        let snapshot = (apiKey, identifier, password, demo, epic, liveEnabled, marginPct)
        lock.unlock()
        try writeKeychain(snapshot)
    }

    func testConnection() async throws -> [String: Any] {
        try await login(force: true)
        let account = try await accounts()
        let market = try await market()
        var out = publicStatus()
        out.merge(account) { _, new in new }
        out.merge(market) { _, new in new }
        out["connected"] = true
        return out
    }

    func accounts() async throws -> [String: Any] {
        let (raw, code) = try await authorized(method: "GET", path: "/api/v1/accounts", body: nil)
        if code < 200 || code >= 300 {
            throw capError("contas Capital.com HTTP \(code): \(apiError(raw))")
        }
        guard let obj = try JSONSerialization.jsonObject(with: raw) as? [String: Any],
              let list = obj["accounts"] as? [[String: Any]], !list.isEmpty else {
            throw capError("Capital.com não retornou conta")
        }
        var pick = list[0]
        for acc in list {
            let preferred = Self.boolValue(acc["preferred"])
            let currency = (acc["currency"] as? String) ?? ""
            if preferred || currency.uppercased() == "USD" {
                pick = acc
                if preferred { break }
            }
        }
        let accountId = (pick["accountId"] as? String) ?? ""
        if accountId.isEmpty {
            throw capError("Capital.com não devolveu accountId (error.null.accountId). Abra a conta CFD em USD na Capital.com e teste de novo.")
        }
        let bal = pick["balance"] as? [String: Any] ?? [:]
        let balance = Self.number(bal["balance"]) ?? 0
        let deposit = Self.number(bal["deposit"]) ?? 0
        let profitLoss = Self.number(bal["profitLoss"]) ?? 0
        var available = Self.number(bal["available"]) ?? 0
        if available <= 0 { available = balance }
        let equity = Self.equity(balance: balance, deposit: deposit, profitLoss: profitLoss)
        lock.lock()
        accountID = accountId
        lock.unlock()
        return [
            "account_id": accountId,
            "currency": (pick["currency"] as? String) ?? "USD",
            "available": available,
            "balance": balance,
            "deposit": deposit,
            "profit_loss": profitLoss,
            "equity": equity
        ]
    }

    func market(epic requested: String? = nil) async throws -> [String: Any] {
        let symbol = resolvedEpic(requested)
        let (raw, code) = try await authorized(method: "GET", path: "/api/v1/markets/\(symbol)", body: nil)
        if code < 200 || code >= 300 {
            throw capError("mercado \(symbol) HTTP \(code): \(apiError(raw))")
        }
        guard let obj = try JSONSerialization.jsonObject(with: raw) as? [String: Any] else {
            throw capError("mercado \(symbol) inválido")
        }
        let minDeal = nested(obj, ["dealingRules", "minDealSize", "value"])
        var step = nested(obj, ["dealingRules", "minSizeIncrement", "value"])
        if step <= 0 { step = nested(obj, ["dealingRules", "minStepDistance", "value"]) }
        if step <= 0 { step = minDeal }
        let margin = nested(obj, ["instrument", "marginFactor"])
        var lev = 1.0
        if margin > 0 && margin <= 1 { lev = 1 / margin }
        else if margin > 1 { lev = 100 / margin }
        let bid = nested(obj, ["snapshot", "bid"])
        let offer = nested(obj, ["snapshot", "offer"])
        let status = nestedString(obj, ["snapshot", "marketStatus"])
        return [
            "epic": symbol,
            "min_deal_size": minDeal,
            "size_step": step,
            "margin_factor": margin,
            "leverage": lev,
            "bid": bid,
            "offer": offer,
            "market_status": status,
            "tradeable": status.uppercased() == "TRADEABLE" || status.isEmpty
        ]
    }

    func candles(tf: String, limit: Int, epic requested: String? = nil) async throws -> [[String: Any]] {
        let symbol = resolvedEpic(requested)
        let resolution: String
        switch tf {
        case "5m": resolution = "MINUTE_5"
        case "1h": resolution = "HOUR"
        default: resolution = "MINUTE_15"
        }
        let maxN = max(20, min(limit <= 0 ? 100 : limit, 200))
        let path = "/api/v1/prices/\(symbol)?resolution=\(resolution)&max=\(maxN)"
        let (raw, code) = try await authorized(method: "GET", path: path, body: nil)
        if code < 200 || code >= 300 {
            throw capError("velas Capital.com HTTP \(code): \(apiError(raw))")
        }
        guard let obj = try JSONSerialization.jsonObject(with: raw) as? [String: Any],
              let prices = obj["prices"] as? [[String: Any]] else {
            throw capError("velas Capital.com inválidas")
        }
        var out: [[String: Any]] = []
        let fmt = DateFormatter()
        fmt.locale = Locale(identifier: "en_US_POSIX")
        fmt.timeZone = TimeZone(secondsFromGMT: 0)
        fmt.dateFormat = "yyyy-MM-dd'T'HH:mm:ss"
        let iso = ISO8601DateFormatter()
        for p in prices {
            let stamp = (p["snapshotTimeUTC"] as? String) ?? (p["snapshotTime"] as? String) ?? ""
            let date = fmt.date(from: stamp) ?? iso.date(from: stamp)
            guard let date else { continue }
            let open = mid(p["openPrice"])
            let high = mid(p["highPrice"])
            let low = mid(p["lowPrice"])
            let close = mid(p["closePrice"])
            if close <= 0 { continue }
            out.append([
                "ts": Int(date.timeIntervalSince1970),
                "open": open,
                "high": high,
                "low": low,
                "close": close,
                "volume": Self.number(p["lastTradedVolume"]) ?? 0
            ])
        }
        if out.isEmpty { throw capError("Capital.com não devolveu velas de \(symbol)") }
        return out
    }

    func openPosition(side: String, size: Double, stop: Double, profit: Double, epic requested: String? = nil) async throws -> [String: Any] {
        if !(stop > 0) || !(profit > 0) {
            throw capError("ordem recusada: stop e alvo precisam ir no servidor da Capital.com")
        }
        if !(size > 0) { throw capError("tamanho da ordem inválido") }
        let dir = (side.uppercased() == "SHORT" || side.uppercased() == "SELL") ? "SELL" : "BUY"
        let payload: [String: Any] = [
            "epic": resolvedEpic(requested),
            "direction": dir,
            "size": size,
            "stopLevel": stop,
            "profitLevel": profit
        ]
        let (raw, code) = try await authorized(method: "POST", path: "/api/v1/positions", body: payload)
        if code < 200 || code >= 300 {
            throw capError("abertura Capital.com HTTP \(code): \(apiError(raw))")
        }
        guard let obj = try JSONSerialization.jsonObject(with: raw) as? [String: Any],
              let ref = obj["dealReference"] as? String, !ref.isEmpty else {
            throw capError("Capital.com não devolveu dealReference")
        }
        return try await confirm(ref)
    }

    func confirm(_ dealRef: String) async throws -> [String: Any] {
        var last = "confirmação Capital.com sem resposta"
        for _ in 0..<6 {
            let (raw, code) = try await authorized(method: "GET", path: "/api/v1/confirms/\(dealRef)", body: nil)
            if code >= 200 && code < 300,
               let obj = try JSONSerialization.jsonObject(with: raw) as? [String: Any] {
                let status = ((obj["dealStatus"] as? String) ?? (obj["status"] as? String) ?? "").uppercased()
                if status == "REJECTED" || status == "DECLINED" {
                    let reason = (obj["reason"] as? String) ?? (obj["errorCode"] as? String) ?? apiError(raw)
                    throw capError("Capital.com recusou a ordem: \(reason)")
                }
                let dealID = (obj["dealId"] as? String) ?? ""
                let level = Self.number(obj["level"]) ?? 0
                if !dealID.isEmpty {
                    return ["deal_id": dealID, "level": level, "deal_reference": dealRef, "status": status]
                }
                last = "confirmação ainda sem dealId"
            } else {
                last = "confirmação Capital.com HTTP \(code): \(apiError(raw))"
            }
            try await Task.sleep(nanoseconds: 400_000_000)
        }
        throw capError(last)
    }

    func updateStops(dealID: String, stop: Double, profit: Double) async throws {
        if dealID.isEmpty { throw capError("dealId vazio") }
        var payload: [String: Any] = [:]
        if stop > 0 { payload["stopLevel"] = stop }
        if profit > 0 { payload["profitLevel"] = profit }
        if payload.isEmpty { return }
        let (raw, code) = try await authorized(method: "PUT", path: "/api/v1/positions/\(dealID)", body: payload)
        if code < 200 || code >= 300 {
            throw capError("atualização de stop Capital.com HTTP \(code): \(apiError(raw))")
        }
    }

    func closePosition(dealID: String) async throws -> [String: Any] {
        if dealID.isEmpty { throw capError("dealId vazio") }
        let (raw, code) = try await authorized(method: "DELETE", path: "/api/v1/positions/\(dealID)", body: nil)
        if code < 200 || code >= 300 {
            throw capError("fechamento Capital.com HTTP \(code): \(apiError(raw))")
        }
        if let obj = try? JSONSerialization.jsonObject(with: raw) as? [String: Any],
           let ref = obj["dealReference"] as? String, !ref.isEmpty {
            return (try? await confirm(ref)) ?? ["deal_reference": ref]
        }
        return ["closed": true]
    }

    func listPositions() async throws -> [[String: Any]] {
        let (raw, code) = try await authorized(method: "GET", path: "/api/v1/positions", body: nil)
        if code < 200 || code >= 300 {
            throw capError("posições Capital.com HTTP \(code): \(apiError(raw))")
        }
        guard let obj = try JSONSerialization.jsonObject(with: raw) as? [String: Any] else {
            throw capError("posições Capital.com inválidas")
        }
        let rows = (obj["positions"] as? [[String: Any]]) ?? []
        return rows.map { row in
            let pos = row["position"] as? [String: Any] ?? row
            let market = row["market"] as? [String: Any] ?? [:]
            let direction = ((pos["direction"] as? String) ?? "").uppercased()
            return [
                "deal_id": (pos["dealId"] as? String) ?? "",
                "epic": (market["epic"] as? String) ?? currentEpic(),
                "side": direction == "SELL" ? "SHORT" : "LONG",
                "size": Self.number(pos["size"]) ?? 0,
                "level": Self.number(pos["level"]) ?? 0,
                "stop_level": Self.number(pos["stopLevel"]) ?? 0,
                "profit_level": Self.number(pos["profitLevel"]) ?? 0,
                "upl": Self.number(pos["upl"]) ?? 0,
                "bid": Self.number(market["bid"]) ?? 0,
                "offer": Self.number(market["offer"]) ?? 0
            ]
        }
    }

    func orderSize(price: Double, epic requested: String? = nil) async throws -> Double {
        let account = try await accounts()
        let mkt = try await market(epic: requested)
        let balance = Self.number(account["available"]) ?? Self.number(account["equity"]) ?? 0
        let leverage = Self.number(mkt["leverage"]) ?? 1
        let minDeal = Self.number(mkt["min_deal_size"]) ?? 0.01
        let step = Self.number(mkt["size_step"]) ?? minDeal
        lock.lock()
        let margin = marginPct
        lock.unlock()
        if price <= 0 { return minDeal }
        let lev = leverage > 0 ? leverage : 1
        let notional = balance * margin / 100 * lev
        return Self.roundSize(notional / price, minDeal: minDeal, step: step)
    }

    // MARK: - Sessão

    private func login(force: Bool) async throws {
        lock.lock()
        let fresh = !cst.isEmpty && !security.isEmpty && Date().timeIntervalSince(sessionAt) < sessionTTL
        let key = apiKey
        let user = identifier
        let pass = password
        let urlBase = baseURL
        lock.unlock()
        if fresh && !force { return }
        if key.isEmpty || user.isEmpty || pass.isEmpty {
            throw capError("Capital.com sem API key, e-mail ou senha no Keychain")
        }
        guard let url = URL(string: urlBase + "/api/v1/session") else { throw capError("URL Capital.com inválida") }
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue(key, forHTTPHeaderField: "X-CAP-API-KEY")
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONSerialization.data(withJSONObject: [
            "identifier": user,
            "password": pass,
            "encryptedPassword": false
        ])
        let (data, resp) = try await session.data(for: req)
        let http = resp as? HTTPURLResponse
        let code = http?.statusCode ?? 0
        if code < 200 || code >= 300 {
            throw capError("login Capital.com HTTP \(code): \(apiError(data))")
        }
        let newCST = http?.value(forHTTPHeaderField: "CST") ?? ""
        let newSec = http?.value(forHTTPHeaderField: "X-SECURITY-TOKEN") ?? ""
        if newCST.isEmpty || newSec.isEmpty {
            throw capError("login Capital.com sem CST/X-SECURITY-TOKEN")
        }
        lock.lock()
        cst = newCST
        security = newSec
        sessionAt = Date()
        lock.unlock()
    }

    private func authorized(method: String, path: String, body: [String: Any]?) async throws -> (Data, Int) {
        try await login(force: false)
        let first = try await send(method: method, path: path, body: body)
        if first.1 == 401 {
            try await login(force: true)
            return try await send(method: method, path: path, body: body)
        }
        return first
    }

    private func send(method: String, path: String, body: [String: Any]?) async throws -> (Data, Int) {
        lock.lock()
        let urlBase = baseURL
        let key = apiKey
        let tokenCST = cst
        let tokenSec = security
        lock.unlock()
        guard let url = URL(string: urlBase + path) else { throw capError("URL Capital.com inválida") }
        var req = URLRequest(url: url)
        req.httpMethod = method
        req.setValue(key, forHTTPHeaderField: "X-CAP-API-KEY")
        req.setValue(tokenCST, forHTTPHeaderField: "CST")
        req.setValue(tokenSec, forHTTPHeaderField: "X-SECURITY-TOKEN")
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        let (data, resp) = try await session.data(for: req)
        return (data, (resp as? HTTPURLResponse)?.statusCode ?? 0)
    }

    private func currentEpic() -> String {
        lock.lock(); defer { lock.unlock() }
        return epic.isEmpty ? "GOLD" : epic
    }

    private func resolvedEpic(_ requested: String?) -> String {
        let trimmed = (requested ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if !trimmed.isEmpty { return trimmed }
        return currentEpic()
    }

    // MARK: - Keychain

    private func loadKeychain() {
        apiKey = readKey("api_key")
        identifier = readKey("identifier")
        password = readKey("password")
        demo = readKey("demo") != "0"
        let savedEpic = readKey("epic")
        if !savedEpic.isEmpty { epic = savedEpic }
        liveEnabled = readKey("live_enabled") == "1"
        if let m = Double(readKey("margin_pct")), m >= 1 { marginPct = m }
    }

    private func writeKeychain(_ snap: (String, String, String, Bool, String, Bool, Double)) throws {
        try saveKey("api_key", snap.0)
        try saveKey("identifier", snap.1)
        try saveKey("password", snap.2)
        try saveKey("demo", snap.3 ? "1" : "0")
        try saveKey("epic", snap.4)
        try saveKey("live_enabled", snap.5 ? "1" : "0")
        try saveKey("margin_pct", String(snap.6))
    }

    private func saveKey(_ account: String, _ value: String) throws {
        let data = Data(value.utf8)
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: keychainService,
            kSecAttrAccount as String: account
        ]
        SecItemDelete(query as CFDictionary)
        var add = query
        add[kSecValueData as String] = data
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        let status = SecItemAdd(add as CFDictionary, nil)
        if status != errSecSuccess {
            throw capError("não foi possível gravar a Capital.com no Keychain (\(status))")
        }
    }

    private func readKey(_ account: String) -> String {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: keychainService,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne
        ]
        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        guard status == errSecSuccess, let data = item as? Data else { return "" }
        return String(data: data, encoding: .utf8) ?? ""
    }

    // MARK: - Helpers

    private func apiError(_ data: Data) -> String {
        if let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
            if let code = obj["errorCode"] as? String, !code.isEmpty {
                if code.contains("null.accountId") || code == "error.null.accountId" {
                    return "error.null.accountId: a Capital.com não associou uma conta CFD. Selecione a conta USD e teste de novo."
                }
                return code
            }
        }
        let text = String(data: data, encoding: .utf8) ?? ""
        return text.isEmpty ? "sem detalhe" : String(text.prefix(180))
    }

    private func capError(_ message: String) -> NSError {
        NSError(domain: "CapitalClient", code: 1, userInfo: [NSLocalizedDescriptionKey: message])
    }

    private func mask(_ value: String) -> String {
        if value.isEmpty { return "" }
        if value.count <= 4 { return "••••" }
        return "••••" + value.suffix(4)
    }

    private func maskIdentifier(_ value: String) -> String {
        guard let at = value.firstIndex(of: "@") else { return mask(value) }
        let name = value[..<at]
        let head = name.prefix(1)
        return "\(head)•••\(value[at...])"
    }

    private func nested(_ obj: [String: Any], _ keys: [String]) -> Double {
        var cur: Any = obj
        for key in keys {
            guard let m = cur as? [String: Any], let next = m[key] else { return 0 }
            cur = next
        }
        return Self.number(cur) ?? 0
    }

    private func nestedString(_ obj: [String: Any], _ keys: [String]) -> String {
        var cur: Any = obj
        for key in keys {
            guard let m = cur as? [String: Any], let next = m[key] else { return "" }
            cur = next
        }
        return (cur as? String) ?? ""
    }

    private func mid(_ value: Any?) -> Double {
        guard let m = value as? [String: Any] else { return Self.number(value) ?? 0 }
        let bid = Self.number(m["bid"]) ?? 0
        let ask = Self.number(m["ask"]) ?? 0
        if bid > 0 && ask > 0 { return (bid + ask) / 2 }
        return bid > 0 ? bid : ask
    }

    static func equity(balance: Double, deposit: Double, profitLoss: Double) -> Double {
        if deposit > 0 {
            let fromFunds = deposit + profitLoss
            if abs(balance - fromFunds) <= 0.02 { return balance }
            if abs(balance - deposit) <= 0.02 { return balance + profitLoss }
            return fromFunds
        }
        if balance > 0 { return balance }
        return balance + profitLoss
    }

    static func roundSize(_ size: Double, minDeal: Double, step: Double) -> Double {
        var step = step
        if step <= 0 { step = minDeal }
        if step <= 0 { step = 0.01 }
        var size = size
        if size < minDeal { size = minDeal }
        var steps = floor((size / step) + 1e-9) * step
        if steps < minDeal { steps = minDeal }
        return (steps * 1_000_000).rounded() / 1_000_000
    }

    static func number(_ v: Any?) -> Double? {
        if let n = v as? Double { return n }
        if let n = v as? Int { return Double(n) }
        if let n = v as? NSNumber { return n.doubleValue }
        if let s = v as? String { return Double(s) }
        return nil
    }

    static func boolValue(_ v: Any?) -> Bool {
        if let b = v as? Bool { return b }
        if let n = v as? NSNumber { return n.boolValue }
        if let s = v as? String { return s == "1" || s.lowercased() == "true" }
        return false
    }
}
