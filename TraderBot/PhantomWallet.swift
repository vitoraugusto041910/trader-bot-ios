import CryptoKit
import Foundation
import Security
import UIKit

/// Carteira Phantom / Solana. A chave dedicada e a sessão ficam no Keychain. A seed phrase nunca é pedida.
final class PhantomWallet {
    static let shared = PhantomWallet()

    private let service = "com.vitor.traderbot.phantom"
    private let redirect = "traderbot://phantom"
    private let solMint = "So11111111111111111111111111111111111111112"
    private let lock = NSLock()

    private var mode = "approve" // approve | dedicated
    private var rpcURL = "https://api.mainnet-beta.solana.com"
    private var slippageBps = 300
    private var maxSOL = 0.05
    private var maxPositions = 1
    private var reserveSOL = 0.01
    private var maxImpactPct = 3.0
    private var priorityLamports = 100_000
    private var dailyLossSOL = 0.15

    private var dappSecret = Data()
    private var dappPublic = Data()
    private var phantomPublic = Data()
    private var session = ""
    private var walletPubkey = ""
    private var dedicatedSecret = Data() // 64 bytes

    private var pending: ((Result<[String: Any], Error>) -> Void)?

    private lazy var sessionHTTP: URLSession = {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 20
        cfg.timeoutIntervalForResource = 30
        return URLSession(configuration: cfg)
    }()

    private init() { load() }

    func publicStatus() -> [String: Any] {
        lock.lock(); defer { lock.unlock() }
        return [
            "mode": mode,
            "rpc_url": rpcURL,
            "slippage_bps": slippageBps,
            "max_sol": maxSOL,
            "max_positions": maxPositions,
            "reserve_sol": reserveSOL,
            "max_impact_pct": maxImpactPct,
            "priority_lamports": priorityLamports,
            "daily_loss_sol": dailyLossSOL,
            "connected": !walletPubkey.isEmpty,
            "address": walletPubkey,
            "has_dedicated": dedicatedSecret.count == 64,
            "dedicated_masked": dedicatedSecret.count == 64 ? "•••• salva no Keychain" : ""
        ]
    }

    func saveSettings(_ body: [String: Any]) {
        lock.lock()
        if let m = body["mode"] as? String, m == "dedicated" || m == "approve" { mode = m }
        if let rpc = body["rpc_url"] as? String, rpc.lowercased().hasPrefix("https://") { rpcURL = rpc }
        if let n = CapitalClient.number(body["slippage_bps"]), n >= 10, n <= 1500 { slippageBps = Int(n) }
        if let n = CapitalClient.number(body["max_sol"]), n > 0, n <= 5 { maxSOL = n }
        if let n = CapitalClient.number(body["max_positions"]), n >= 1, n <= 4 { maxPositions = Int(n) }
        if let n = CapitalClient.number(body["reserve_sol"]), n >= 0.01 { reserveSOL = n }
        if let n = CapitalClient.number(body["max_impact_pct"]), n > 0, n <= 15 { maxImpactPct = n }
        if let n = CapitalClient.number(body["priority_lamports"]), n >= 0 { priorityLamports = Int(n) }
        if let n = CapitalClient.number(body["daily_loss_sol"]), n > 0 { dailyLossSOL = n }
        lock.unlock()
        persistSettings()
    }

    func importDedicated(_ secretB58: String) throws -> [String: Any] {
        let raw = try Base58.decode(secretB58.trimmingCharacters(in: .whitespacesAndNewlines))
        guard raw.count == 64 else { throw err("a chave dedicada precisa ser o export base58 de 64 bytes da Phantom") }
        let seed = raw.prefix(32)
        let key = try Curve25519.Signing.PrivateKey(rawRepresentation: seed)
        let pub = Base58.encode(Data(key.publicKey.rawRepresentation))
        lock.lock()
        dedicatedSecret = raw
        mode = "dedicated"
        walletPubkey = pub
        lock.unlock()
        try saveKey("dedicated", Base58.encode(raw))
        persistSettings()
        var st = publicStatus()
        st["address"] = pub
        return st
    }

    func removeWallet() {
        lock.lock()
        dedicatedSecret = Data()
        walletPubkey = ""
        session = ""
        phantomPublic = Data()
        lock.unlock()
        deleteKey("dedicated")
        deleteKey("session")
        deleteKey("wallet")
        deleteKey("phantom_pub")
    }

    func connectURL() throws -> String {
        try ensureDappKey()
        lock.lock()
        let pub = Base58.encode(dappPublic)
        lock.unlock()
        var c = URLComponents(string: "https://phantom.app/ul/v1/connect")!
        c.queryItems = [
            URLQueryItem(name: "app_url", value: redirect),
            URLQueryItem(name: "dapp_encryption_public_key", value: pub),
            URLQueryItem(name: "redirect_link", value: redirect),
            URLQueryItem(name: "cluster", value: "mainnet-beta")
        ]
        return c.url!.absoluteString
    }

    func signURL(transactionB58: String) throws -> String {
        lock.lock()
        let sess = session
        let sharedReady = !phantomPublic.isEmpty && !dappSecret.isEmpty
        lock.unlock()
        guard sharedReady, !sess.isEmpty else { throw err("conecte a Phantom antes de assinar") }
        let payload = try JSONSerialization.data(withJSONObject: ["transaction": transactionB58, "session": sess])
        let boxed = try box(payload)
        lock.lock()
        let dappPub = Base58.encode(dappPublic)
        lock.unlock()
        var c = URLComponents(string: "https://phantom.app/ul/v1/signTransaction")!
        c.queryItems = [
            URLQueryItem(name: "dapp_encryption_public_key", value: dappPub),
            URLQueryItem(name: "nonce", value: boxed.nonce),
            URLQueryItem(name: "redirect_link", value: redirect),
            URLQueryItem(name: "payload", value: boxed.payload)
        ]
        return c.url!.absoluteString
    }

    func handleRedirect(_ url: URL) {
        let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
        func q(_ name: String) -> String { items.first(where: { $0.name == name })?.value ?? "" }
        if !q("errorCode").isEmpty {
            finish(.failure(err(q("errorMessage").isEmpty ? "Phantom recusou" : q("errorMessage"))))
            return
        }
        do {
            if !q("phantom_encryption_public_key").isEmpty {
                let phantomPub = try Base58.decode(q("phantom_encryption_public_key"))
                let plain = try openBox(nonceB58: q("nonce"), dataB58: q("data"), theirPub: phantomPub)
                guard let obj = try JSONSerialization.jsonObject(with: plain) as? [String: Any],
                      let pub = obj["public_key"] as? String,
                      let sess = obj["session"] as? String else {
                    throw err("resposta da Phantom sem chave pública")
                }
                lock.lock()
                phantomPublic = phantomPub
                session = sess
                walletPubkey = pub
                mode = "approve"
                lock.unlock()
                try saveKey("session", sess)
                try saveKey("wallet", pub)
                try saveKey("phantom_pub", Base58.encode(phantomPub))
                finish(.success(["address": pub, "connected": true]))
                return
            }
            let their: Data = {
                lock.lock(); defer { lock.unlock() }
                return phantomPublic
            }()
            let plain = try openBox(nonceB58: q("nonce"), dataB58: q("data"), theirPub: their)
            guard let obj = try JSONSerialization.jsonObject(with: plain) as? [String: Any] else {
                throw err("assinatura da Phantom ilegível")
            }
            finish(.success(obj))
        } catch {
            finish(.failure(error))
        }
    }

    func waitForRedirect() async throws -> [String: Any] {
        try await withCheckedThrowingContinuation { cont in
            lock.lock()
            pending = { result in cont.resume(with: result) }
            lock.unlock()
        }
    }

    func balances() async throws -> [String: Any] {
        let address = currentAddress()
        guard !address.isEmpty else { throw err("carteira Phantom não conectada") }
        let lamports = try await rpc("getBalance", params: [address]) as? [String: Any]
        let value = CapitalClient.number(lamports?["value"]) ?? 0
        let tokens = try await tokenHoldings(address)
        return ["address": address, "sol": value / 1_000_000_000, "lamports": value, "tokens": tokens]
    }

    func buildSwap(inputMint: String, outputMint: String, amount: Int) async throws -> [String: Any] {
        let address = currentAddress()
        guard !address.isEmpty else { throw err("carteira Phantom não conectada") }
        lock.lock()
        let slip = slippageBps
        let impactCap = maxImpactPct
        let priority = priorityLamports
        lock.unlock()
        let quoteURL = "https://lite-api.jup.ag/swap/v1/quote?inputMint=\(inputMint)&outputMint=\(outputMint)&amount=\(amount)&slippageBps=\(slip)&swapMode=ExactIn"
        let quote = try await getJSON(quoteURL)
        let impact = abs(CapitalClient.number(quote["priceImpactPct"]) ?? 0) * 100
        let impactPct = abs(CapitalClient.number(quote["priceImpactPct"]) ?? 0) <= 1 ? abs(CapitalClient.number(quote["priceImpactPct"]) ?? 0) * 100 : abs(CapitalClient.number(quote["priceImpactPct"]) ?? 0)
        _ = impact
        if impactPct > impactCap { throw err(String(format: "impacto de preço %.2f%% acima do limite", impactPct)) }
        let body: [String: Any] = [
            "quoteResponse": quote,
            "userPublicKey": address,
            "wrapAndUnwrapSol": true,
            "dynamicComputeUnitLimit": true,
            "prioritizationFeeLamports": priority
        ]
        let swap = try await postJSON("https://lite-api.jup.ag/swap/v1/swap", body: body)
        guard let tx = swap["swapTransaction"] as? String, !tx.isEmpty else { throw err("Jupiter não devolveu a transação") }
        return ["swap_transaction": tx, "out_amount": quote["outAmount"] ?? "", "in_amount": quote["inAmount"] ?? "", "price_impact_pct": impactPct]
    }

    func buildPumpTransaction(mint: String, action: String, amountSOL: Double, slippageBps: Int, priorityFeeSOL: Double, pool: String) async throws -> Data {
        let address = currentAddress()
        guard !address.isEmpty else { throw err("conecte a Phantom antes de operar pump.fun") }
        let tokenMint = mint.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !tokenMint.isEmpty, action == "buy" || action == "sell" else { throw err("ordem pump.fun inv�lida") }
        if action == "buy" && (!amountSOL.isFinite || amountSOL <= 0 || amountSOL > 5) { throw err("valor de compra pump.fun inv�lido") }
        let allowedPools = ["pump", "pump-amm", "auto"]
        let selectedPool = allowedPools.contains(pool) ? pool : "auto"
        let slippage = min(max(Double(slippageBps) / 100.0, 0.1), 15.0)
        let priority = min(max(priorityFeeSOL, 0.00001), 0.01)
        let amountValue: Any
        let denominatedInSol: String
        if action == "sell" {
            amountValue = "100%"
            denominatedInSol = "false"
        } else {
            amountValue = amountSOL
            denominatedInSol = "true"
        }
        let body: [String: Any] = [
            "publicKey": address,
            "action": action,
            "mint": tokenMint,
            "amount": amountValue,
            "denominatedInSol": denominatedInSol,
            "slippage": slippage,
            "priorityFee": priority,
            "pool": selectedPool
        ]
        guard let url = URL(string: "https://pumpportal.fun/api/trade-local") else { throw err("URL da PumpPortal inv�lida") }
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONSerialization.data(withJSONObject: body)
        let (data, response) = try await sessionHTTP.data(for: req)
        let code = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard code == 200, data.count > 80 else {
            let parsed = try? JSONSerialization.jsonObject(with: data)
            let detail = parsed as? [String: Any]
            let message = (detail?["error"] as? String) ?? (detail?["message"] as? String) ?? "pump.fun transaction rejected (HTTP \(code))"
            throw err(message)
        }
        return data
    }

    func signDedicated(transactionB64: String) throws -> String {
        lock.lock()
        let secret = dedicatedSecret
        lock.unlock()
        guard secret.count == 64 else { throw err("carteira dedicada não configurada") }
        guard let raw = Data(base64Encoded: transactionB64) else { throw err("transação inválida") }
        let signed = try Self.signTransaction(raw, secret: secret)
        return signed.base64EncodedString()
    }

    func sendRaw(transactionB64: String) async throws -> String {
        let sig = try await rpc("sendTransaction", params: [transactionB64, ["encoding": "base64", "skipPreflight": false, "preflightCommitment": "confirmed"]])
        guard let signature = sig as? String, !signature.isEmpty else { throw err("RPC não devolveu a assinatura") }
        try await confirm(signature)
        return signature
    }

    func rawTokenAmount(mint: String) async throws -> Int {
        let address = currentAddress()
        guard !address.isEmpty else { throw err("carteira Phantom não conectada") }
        let result = try await rpc("getTokenAccountsByOwner", params: [
            address, ["mint": mint], ["encoding": "jsonParsed"]
        ]) as? [String: Any]
        let rows = (result?["value"] as? [[String: Any]]) ?? []
        var total = 0
        for row in rows {
            let info = (((row["account"] as? [String: Any])?["data"] as? [String: Any])?["parsed"] as? [String: Any])?["info"] as? [String: Any]
            let amount = ((info?["tokenAmount"] as? [String: Any])?["amount"] as? String) ?? "0"
            total += Int(amount) ?? 0
        }
        if total <= 0 { throw err("a carteira não tem esse token para vender") }
        return total
    }

    func sellRouteOK(mint: String, amount: Int) async throws -> Bool {
        let quoteURL = "https://lite-api.jup.ag/swap/v1/quote?inputMint=\(mint)&outputMint=\(solMint)&amount=\(max(amount, 1))&slippageBps=300&swapMode=ExactIn"
        let quote = try await getJSON(quoteURL)
        let out = Int((quote["outAmount"] as? String) ?? "0") ?? 0
        return out > 0
    }

    // MARK: - Crypto

    static func signTransaction(_ raw: Data, secret: Data) throws -> Data {
        guard secret.count == 64 else { throw NSError(domain: "Phantom", code: 1, userInfo: [NSLocalizedDescriptionKey: "chave inválida"]) }
        var bytes = [UInt8](raw)
        var offset = 0
        let sigCount = try readCompact(bytes, offset: &offset)
        guard sigCount >= 1, bytes.count > offset + 64 else {
            throw NSError(domain: "Phantom", code: 2, userInfo: [NSLocalizedDescriptionKey: "transação Solana sem espaço de assinatura"])
        }
        let message = Data(bytes[(offset + sigCount * 64)...])
        let key = try Curve25519.Signing.PrivateKey(rawRepresentation: Data(secret.prefix(32)))
        let sig = try key.signature(for: message)
        for i in 0..<64 { bytes[offset + i] = sig[i] }
        return Data(bytes)
    }

    private static func readCompact(_ bytes: [UInt8], offset: inout Int) throws -> Int {
        var value = 0
        var shift = 0
        while offset < bytes.count {
            let b = Int(bytes[offset]); offset += 1
            value |= (b & 0x7f) << shift
            if b & 0x80 == 0 { return value }
            shift += 7
            if shift > 21 { break }
        }
        throw NSError(domain: "Phantom", code: 3, userInfo: [NSLocalizedDescriptionKey: "compact-u16 inválido"])
    }

    private func ensureDappKey() throws {
        lock.lock()
        let ready = dappSecret.count == 32 && dappPublic.count == 32
        lock.unlock()
        if ready { return }
        var pk = [UInt8](repeating: 0, count: 32)
        var sk = [UInt8](repeating: 0, count: 32)
        let rc = pk.withUnsafeMutableBufferPointer { pkBuf in
            sk.withUnsafeMutableBufferPointer { skBuf in
                crypto_box_curve25519xsalsa20poly1305_tweet_keypair(pkBuf.baseAddress, skBuf.baseAddress)
            }
        }
        guard rc == 0 else { throw err("não foi possível criar a chave da sessão Phantom") }
        lock.lock()
        dappPublic = Data(pk)
        dappSecret = Data(sk)
        lock.unlock()
        try saveKey("dapp_sk", Base58.encode(Data(sk)))
        try saveKey("dapp_pk", Base58.encode(Data(pk)))
    }

    private func box(_ plain: Data) throws -> (nonce: String, payload: String) {
        try ensureDappKey()
        lock.lock()
        let sk = [UInt8](dappSecret)
        let pk = [UInt8](phantomPublic)
        lock.unlock()
        var nonce = [UInt8](repeating: 0, count: 24)
        nonce.withUnsafeMutableBufferPointer { randombytes($0.baseAddress, 24) }
        let msg = [UInt8](plain)
        var padded = [UInt8](repeating: 0, count: 32 + msg.count)
        for i in 0..<msg.count { padded[32 + i] = msg[i] }
        var out = [UInt8](repeating: 0, count: padded.count)
        let rc = out.withUnsafeMutableBufferPointer { outBuf in
            padded.withUnsafeBufferPointer { msgBuf in
                nonce.withUnsafeBufferPointer { nBuf in
                    pk.withUnsafeBufferPointer { pkBuf in
                        sk.withUnsafeBufferPointer { skBuf in
                            crypto_box_curve25519xsalsa20poly1305_tweet(outBuf.baseAddress, msgBuf.baseAddress, UInt64(padded.count), nBuf.baseAddress, pkBuf.baseAddress, skBuf.baseAddress)
                        }
                    }
                }
            }
        }
        guard rc == 0 else { throw err("falha ao criptografar o pedido da Phantom") }
        let cipher = Array(out[16...])
        return (Base58.encode(Data(nonce)), Base58.encode(Data(cipher)))
    }

    private func openBox(nonceB58: String, dataB58: String, theirPub: Data) throws -> Data {
        try ensureDappKey()
        let nonce = [UInt8](try Base58.decode(nonceB58))
        let cipher = [UInt8](try Base58.decode(dataB58))
        guard nonce.count == 24, cipher.count >= 16 else { throw err("resposta criptografada da Phantom inválida") }
        lock.lock()
        let sk = [UInt8](dappSecret)
        lock.unlock()
        var boxed = [UInt8](repeating: 0, count: 16 + cipher.count)
        for i in 0..<cipher.count { boxed[16 + i] = cipher[i] }
        var opened = [UInt8](repeating: 0, count: boxed.count)
        let their = [UInt8](theirPub)
        let rc = opened.withUnsafeMutableBufferPointer { outBuf in
            boxed.withUnsafeBufferPointer { boxBuf in
                nonce.withUnsafeBufferPointer { nBuf in
                    their.withUnsafeBufferPointer { pkBuf in
                        sk.withUnsafeBufferPointer { skBuf in
                            crypto_box_curve25519xsalsa20poly1305_tweet_open(outBuf.baseAddress, boxBuf.baseAddress, UInt64(boxed.count), nBuf.baseAddress, pkBuf.baseAddress, skBuf.baseAddress)
                        }
                    }
                }
            }
        }
        guard rc == 0 else { throw err("não foi possível abrir a resposta da Phantom") }
        return Data(opened[32...])
    }

    // MARK: - RPC / HTTP

    private func rpc(_ method: String, params: [Any]) async throws -> Any {
        lock.lock(); let url = rpcURL; lock.unlock()
        let body: [String: Any] = ["jsonrpc": "2.0", "id": 1, "method": method, "params": params]
        let obj = try await postJSON(url, body: body)
        if let e = obj["error"] as? [String: Any] {
            throw err((e["message"] as? String) ?? "erro RPC")
        }
        return obj["result"] as Any
    }

    private func confirm(_ signature: String) async throws {
        for _ in 0..<20 {
            let result = try await rpc("getSignatureStatuses", params: [[signature], ["searchTransactionHistory": true]]) as? [String: Any]
            let value = (result?["value"] as? [Any])?.first
            if let row = value as? [String: Any] {
                if row["err"] != nil && !(row["err"] is NSNull) { throw err("transação falhou on-chain") }
                let st = (row["confirmationStatus"] as? String) ?? ""
                if st == "confirmed" || st == "finalized" { return }
            }
            try await Task.sleep(nanoseconds: 700_000_000)
        }
        throw err("a transação foi enviada, mas ainda não confirmou")
    }

    private func tokenHoldings(_ address: String) async throws -> [[String: Any]] {
        let result = try await rpc("getTokenAccountsByOwner", params: [
            address,
            ["programId": "TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA"],
            ["encoding": "jsonParsed"]
        ]) as? [String: Any]
        let rows = (result?["value"] as? [[String: Any]]) ?? []
        return rows.compactMap { row in
            let info = (((row["account"] as? [String: Any])?["data"] as? [String: Any])?["parsed"] as? [String: Any])?["info"] as? [String: Any]
            let mint = (info?["mint"] as? String) ?? ""
            let amount = ((info?["tokenAmount"] as? [String: Any])?["uiAmount"] as? Double) ?? 0
            if mint.isEmpty || amount <= 0 { return nil }
            return ["mint": mint, "amount": amount]
        }
    }

    private func getJSON(_ urlString: String) async throws -> [String: Any] {
        guard let url = URL(string: urlString) else { throw err("URL inválida") }
        let (data, resp) = try await sessionHTTP.data(from: url)
        let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
        guard code >= 200 && code < 300, let obj = try JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            throw err("HTTP \(code) em \(url.host ?? "")")
        }
        return obj
    }

    private func postJSON(_ urlString: String, body: [String: Any]) async throws -> [String: Any] {
        guard let url = URL(string: urlString), url.scheme == "https" else { throw err("RPC precisa ser HTTPS") }
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSONSerialization.data(withJSONObject: body)
        let (data, resp) = try await sessionHTTP.data(for: req)
        let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
        guard code >= 200 && code < 300, let obj = try JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            throw err("HTTP \(code)")
        }
        return obj
    }

    private func currentAddress() -> String {
        lock.lock(); defer { lock.unlock() }
        return walletPubkey
    }

    private func finish(_ result: Result<[String: Any], Error>) {
        lock.lock()
        let cb = pending
        pending = nil
        lock.unlock()
        cb?(result)
    }

    private func err(_ message: String) -> NSError {
        NSError(domain: "PhantomWallet", code: 1, userInfo: [NSLocalizedDescriptionKey: message])
    }

    // MARK: - Keychain

    private func load() {
        mode = readKey("mode").isEmpty ? "approve" : readKey("mode")
        let rpc = readKey("rpc")
        if rpc.hasPrefix("https://") { rpcURL = rpc }
        if let v = Double(readKey("slippage")), v > 0 { slippageBps = Int(v) }
        if let v = Double(readKey("max_sol")), v > 0 { maxSOL = v }
        if let sk = try? Base58.decode(readKey("dapp_sk")), let pk = try? Base58.decode(readKey("dapp_pk")), sk.count == 32, pk.count == 32 {
            dappSecret = sk; dappPublic = pk
        }
        if let dedicated = try? Base58.decode(readKey("dedicated")), dedicated.count == 64 {
            dedicatedSecret = dedicated
            if let key = try? Curve25519.Signing.PrivateKey(rawRepresentation: Data(dedicated.prefix(32))) {
                walletPubkey = Base58.encode(Data(key.publicKey.rawRepresentation))
            }
        }
        let savedWallet = readKey("wallet")
        if walletPubkey.isEmpty { walletPubkey = savedWallet }
        session = readKey("session")
        if let pp = try? Base58.decode(readKey("phantom_pub")) { phantomPublic = pp }
    }

    private func persistSettings() {
        lock.lock()
        let snap = (mode, rpcURL, slippageBps, maxSOL)
        lock.unlock()
        try? saveKey("mode", snap.0)
        try? saveKey("rpc", snap.1)
        try? saveKey("slippage", String(snap.2))
        try? saveKey("max_sol", String(snap.3))
    }

    private func saveKey(_ account: String, _ value: String) throws {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account
        ]
        SecItemDelete(query as CFDictionary)
        var add = query
        add[kSecValueData as String] = Data(value.utf8)
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        let status = SecItemAdd(add as CFDictionary, nil)
        if status != errSecSuccess { throw err("Keychain recusou gravar a carteira") }
    }

    private func readKey(_ account: String) -> String {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne
        ]
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess, let data = item as? Data else { return "" }
        return String(data: data, encoding: .utf8) ?? ""
    }

    private func deleteKey(_ account: String) {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account
        ]
        SecItemDelete(query as CFDictionary)
    }
}

enum Base58 {
    private static let alphabet = Array("123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz")

    static func encode(_ data: Data) -> String {
        var zeros = 0
        for b in data { if b == 0 { zeros += 1 } else { break } }
        var digits = [Int](repeating: 0, count: data.count * 138 / 100 + 1)
        var length = 0
        for b in data {
            var carry = Int(b)
            var i = 0
            var j = digits.count - 1
            while j >= 0 && (carry != 0 || i < length) {
                carry += 256 * digits[j]
                digits[j] = carry % 58
                carry /= 58
                i += 1
                j -= 1
            }
            length = i
        }
        var start = digits.count - length
        while start < digits.count && digits[start] == 0 { start += 1 }
        var out = String(repeating: "1", count: zeros)
        while start < digits.count {
            out.append(alphabet[digits[start]])
            start += 1
        }
        return out
    }

    static func decode(_ string: String) throws -> Data {
        var zeros = 0
        for ch in string { if ch == "1" { zeros += 1 } else { break } }
        var bytes = [UInt8](repeating: 0, count: string.count)
        var length = 0
        for ch in string {
            guard let idx = alphabet.firstIndex(of: ch) else {
                throw NSError(domain: "Base58", code: 1, userInfo: [NSLocalizedDescriptionKey: "base58 inválido"])
            }
            var carry = idx
            var i = 0
            var j = bytes.count - 1
            while j >= 0 && (carry != 0 || i < length) {
                carry += 58 * Int(bytes[j])
                bytes[j] = UInt8(carry % 256)
                carry /= 256
                i += 1
                j -= 1
            }
            length = i
        }
        var start = bytes.count - length
        while start < bytes.count && bytes[start] == 0 { start += 1 }
        return Data(repeating: 0, count: zeros) + Data(bytes[start...])
    }
}
