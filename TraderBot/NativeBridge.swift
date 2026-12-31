import CryptoKit
import Foundation
import Security
import UIKit
import UserNotifications

/// Ponte genérica JS↔nativo (bridgeVersion 1). Não registra segredos.
enum NativeBridge {
    static let bridgeVersion = 1
    static let capabilities = [
        "http.request",
        "keychain.get", "keychain.set", "keychain.delete",
        "crypto.sign", "crypto.keypairFromSeed", "crypto.boxKeypair", "crypto.box", "crypto.boxOpen",
        "crypto.sha256", "crypto.random",
        "base58.encode", "base58.decode", "base64.encode", "base64.decode",
        "openURL",
        "app.info",
        "notify.local",
        "haptics"
    ]

    private static let keychainService = "com.vitor.traderbot.kv"
    private static let maxBody = 4 * 1024 * 1024

    static func handle(_ body: [String: Any]) async throws -> Any {
        let op = (body["op"] as? String) ?? ""
        switch op {
        case "http.request":
            return try await httpRequest(body)
        case "keychain.get":
            if let value = readKey(try keyName(body)) { return ["value": value] }
            return ["value": NSNull()]
        case "keychain.set":
            let key = try keyName(body)
            guard let value = body["value"] as? String else { throw fail("keychain.set precisa de value") }
            try saveKey(key, value)
            return ["ok": true]
        case "keychain.delete":
            deleteKey(try keyName(body))
            return ["ok": true]
        case "crypto.sign":
            return try sign(body)
        case "crypto.keypairFromSeed":
            return try keypairFromSeed(body)
        case "crypto.boxKeypair":
            return try boxKeypair()
        case "crypto.box":
            return try boxSeal(body)
        case "crypto.boxOpen":
            return try boxOpen(body)
        case "crypto.sha256":
            let data = try bytes(body, "data")
            return ["hex": SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined(),
                    "base64": Data(SHA256.hash(data: data)).base64EncodedString()]
        case "crypto.random":
            let count = min(max(Int(CapitalClient.number(body["count"]) ?? 32), 1), 1024)
            var buf = [UInt8](repeating: 0, count: count)
            buf.withUnsafeMutableBufferPointer { randombytes($0.baseAddress, UInt64(count)) }
            return ["base64": Data(buf).base64EncodedString(), "base58": Base58.encode(Data(buf))]
        case "base58.encode":
            return ["text": Base58.encode(try bytes(body, "data"))]
        case "base58.decode":
            let raw = try Base58.decode((body["text"] as? String) ?? "")
            return ["base64": raw.base64EncodedString()]
        case "base64.encode":
            return ["text": try bytes(body, "data").base64EncodedString()]
        case "base64.decode":
            guard let raw = Data(base64Encoded: (body["text"] as? String) ?? "") else { throw fail("base64 inválido") }
            return ["base64": raw.base64EncodedString(), "text": String(data: raw, encoding: .utf8) as Any]
        case "openURL":
            return try await openURL(body)
        case "app.info":
            let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
            let build = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? ""
            return ["nativeVersion": version, "buildVersion": build, "bridgeVersion": bridgeVersion, "capabilities": capabilities]
        case "notify.local":
            let title = (body["title"] as? String) ?? "Trader Bot"
            let text = (body["body"] as? String) ?? ""
            BackgroundKeeper.shared.sendNotification(title: title, body: text)
            return ["ok": true]
        case "haptics":
            let style = (body["style"] as? String) ?? "medium"
            await MainActor.run {
                let mapped: UIImpactFeedbackGenerator.FeedbackStyle = style == "light" ? .light : (style == "heavy" ? .heavy : .medium)
                UIImpactFeedbackGenerator(style: mapped).impactOccurred()
            }
            return ["ok": true]
        default:
            throw fail("operação nativa desconhecida")
        }
    }

    private static func httpRequest(_ body: [String: Any]) async throws -> [String: Any] {
        guard let urlString = body["url"] as? String, let url = URL(string: urlString), url.scheme?.lowercased() == "https" else {
            throw fail("http.request aceita somente URL https")
        }
        let method = ((body["method"] as? String) ?? "GET").uppercased()
        let timeout = min(max((CapitalClient.number(body["timeoutMs"]) ?? 15000) / 1000, 1), 60)
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = timeout
        cfg.timeoutIntervalForResource = timeout + 5
        cfg.requestCachePolicy = .reloadIgnoringLocalCacheData
        let session = URLSession(configuration: cfg)
        var req = URLRequest(url: url)
        req.httpMethod = method
        if let headers = body["headers"] as? [String: Any] {
            for (k, v) in headers {
                req.setValue(String(describing: v), forHTTPHeaderField: k)
            }
        }
        if let text = body["body"] as? String, !text.isEmpty {
            if (body["bodyEncoding"] as? String) == "base64" {
                guard let raw = Data(base64Encoded: text) else { throw fail("body base64 inválido") }
                req.httpBody = raw
            } else {
                req.httpBody = Data(text.utf8)
            }
        }
        let (data, resp) = try await session.data(for: req)
        if data.count > maxBody { throw fail("resposta maior que 4 MB") }
        let http = resp as? HTTPURLResponse
        var headers: [String: String] = [:]
        http?.allHeaderFields.forEach { key, value in
            headers[String(describing: key)] = String(describing: value)
        }
        return [
            "status": http?.statusCode ?? 0,
            "headers": headers,
            "body": data.base64EncodedString(),
            "bodyText": String(data: data, encoding: .utf8) as Any
        ]
    }

    private static func sign(_ body: [String: Any]) throws -> [String: Any] {
        let secret = try bytes(body, "secretKey")
        let message = try bytes(body, "message")
        guard secret.count == 64 else { throw fail("secretKey ed25519 precisa ter 64 bytes") }
        var signed = [UInt8](repeating: 0, count: message.count + 64)
        var signedLen: UInt64 = 0
        let rc = signed.withUnsafeMutableBufferPointer { outBuf in
            message.withUnsafeBytes { msgBuf in
                secret.withUnsafeBytes { skBuf in
                    crypto_sign_ed25519_tweet(outBuf.baseAddress, &signedLen, msgBuf.bindMemory(to: UInt8.self).baseAddress, UInt64(message.count), skBuf.bindMemory(to: UInt8.self).baseAddress)
                }
            }
        }
        guard rc == 0, signedLen >= 64 else { throw fail("falha ao assinar") }
        let signature = Data(signed.prefix(64))
        return ["signature": signature.base64EncodedString(), "signatureBase58": Base58.encode(signature)]
    }

    private static func keypairFromSeed(_ body: [String: Any]) throws -> [String: Any] {
        let seed = try bytes(body, "seed")
        guard seed.count == 32 else { throw fail("seed precisa ter 32 bytes") }
        var pk = [UInt8](repeating: 0, count: 32)
        var sk = [UInt8](repeating: 0, count: 64)
        let rc = pk.withUnsafeMutableBufferPointer { pkBuf in
            sk.withUnsafeMutableBufferPointer { skBuf in
                seed.withUnsafeBytes { seedBuf in
                    tb_crypto_sign_seed_keypair(pkBuf.baseAddress, skBuf.baseAddress, seedBuf.bindMemory(to: UInt8.self).baseAddress)
                }
            }
        }
        guard rc == 0 else { throw fail("falha ao derivar a chave") }
        return ["publicKey": Data(pk).base64EncodedString(), "secretKey": Data(sk).base64EncodedString(),
                "publicKeyBase58": Base58.encode(Data(pk)), "secretKeyBase58": Base58.encode(Data(sk))]
    }

    private static func boxKeypair() throws -> [String: Any] {
        var pk = [UInt8](repeating: 0, count: 32)
        var sk = [UInt8](repeating: 0, count: 32)
        let rc = pk.withUnsafeMutableBufferPointer { pkBuf in
            sk.withUnsafeMutableBufferPointer { skBuf in
                crypto_box_curve25519xsalsa20poly1305_tweet_keypair(pkBuf.baseAddress, skBuf.baseAddress)
            }
        }
        guard rc == 0 else { throw fail("falha ao criar chave box") }
        return ["publicKey": Data(pk).base64EncodedString(), "secretKey": Data(sk).base64EncodedString(),
                "publicKeyBase58": Base58.encode(Data(pk))]
    }

    private static func boxSeal(_ body: [String: Any]) throws -> [String: Any] {
        let message = [UInt8](try bytes(body, "message"))
        let nonce = [UInt8](try bytes(body, "nonce"))
        let their = [UInt8](try bytes(body, "theirPublicKey"))
        let mine = [UInt8](try bytes(body, "mySecretKey"))
        guard nonce.count == 24, their.count == 32, mine.count == 32 else { throw fail("chave ou nonce box inválido") }
        var padded = [UInt8](repeating: 0, count: 32 + message.count)
        for i in 0..<message.count { padded[32 + i] = message[i] }
        var out = [UInt8](repeating: 0, count: padded.count)
        let rc = out.withUnsafeMutableBufferPointer { outBuf in
            padded.withUnsafeBufferPointer { msgBuf in
                nonce.withUnsafeBufferPointer { nBuf in
                    their.withUnsafeBufferPointer { pkBuf in
                        mine.withUnsafeBufferPointer { skBuf in
                            crypto_box_curve25519xsalsa20poly1305_tweet(outBuf.baseAddress, msgBuf.baseAddress, UInt64(padded.count), nBuf.baseAddress, pkBuf.baseAddress, skBuf.baseAddress)
                        }
                    }
                }
            }
        }
        guard rc == 0 else { throw fail("falha no crypto_box") }
        return ["box": Data(out[16...]).base64EncodedString()]
    }

    private static func boxOpen(_ body: [String: Any]) throws -> [String: Any] {
        let cipher = [UInt8](try bytes(body, "box"))
        let nonce = [UInt8](try bytes(body, "nonce"))
        let their = [UInt8](try bytes(body, "theirPublicKey"))
        let mine = [UInt8](try bytes(body, "mySecretKey"))
        guard nonce.count == 24, their.count == 32, mine.count == 32, cipher.count >= 16 else { throw fail("box inválido") }
        var boxed = [UInt8](repeating: 0, count: 16 + cipher.count)
        for i in 0..<cipher.count { boxed[16 + i] = cipher[i] }
        var opened = [UInt8](repeating: 0, count: boxed.count)
        let rc = opened.withUnsafeMutableBufferPointer { outBuf in
            boxed.withUnsafeBufferPointer { boxBuf in
                nonce.withUnsafeBufferPointer { nBuf in
                    their.withUnsafeBufferPointer { pkBuf in
                        mine.withUnsafeBufferPointer { skBuf in
                            crypto_box_curve25519xsalsa20poly1305_tweet_open(outBuf.baseAddress, boxBuf.baseAddress, UInt64(boxed.count), nBuf.baseAddress, pkBuf.baseAddress, skBuf.baseAddress)
                        }
                    }
                }
            }
        }
        guard rc == 0 else { throw fail("não foi possível abrir o box") }
        let plain = Data(opened[32...])
        return ["message": plain.base64EncodedString(), "text": String(data: plain, encoding: .utf8) as Any]
    }

    private static func openURL(_ body: [String: Any]) async throws -> [String: Any] {
        guard let raw = body["url"] as? String, let url = URL(string: raw), let scheme = url.scheme?.lowercased() else {
            throw fail("URL inválida")
        }
        let blocked = ["file", "javascript", "data"]
        if blocked.contains(scheme) { throw fail("esquema de URL bloqueado") }
        let opened = await withCheckedContinuation { (cont: CheckedContinuation<Bool, Never>) in
            DispatchQueue.main.async {
                UIApplication.shared.open(url, options: [:]) { ok in cont.resume(returning: ok) }
            }
        }
        return ["opened": opened]
    }

    private static func bytes(_ body: [String: Any], _ key: String) throws -> Data {
        if let b64 = body[key] as? String, let data = Data(base64Encoded: b64) { return data }
        if let text = body[key] as? String { return Data(text.utf8) }
        throw fail("campo \(key) ausente")
    }

    private static func keyName(_ body: [String: Any]) throws -> String {
        let key = ((body["key"] as? String) ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let allowed = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "._-"))
        guard !key.isEmpty, key.count <= 128, key.unicodeScalars.allSatisfy({ allowed.contains($0) }) else {
            throw fail("chave do Keychain inválida")
        }
        return key
    }

    private static func saveKey(_ account: String, _ value: String) throws {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: keychainService,
            kSecAttrAccount as String: account
        ]
        SecItemDelete(query as CFDictionary)
        var add = query
        add[kSecValueData as String] = Data(value.utf8)
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        if SecItemAdd(add as CFDictionary, nil) != errSecSuccess { throw fail("Keychain recusou gravar") }
    }

    private static func readKey(_ account: String) -> String? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: keychainService,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne
        ]
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess, let data = item as? Data else { return nil }
        return String(data: data, encoding: .utf8)
    }

    private static func deleteKey(_ account: String) {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: keychainService,
            kSecAttrAccount as String: account
        ]
        SecItemDelete(query as CFDictionary)
    }

    private static func fail(_ message: String) -> NSError {
        NSError(domain: "NativeBridge", code: 1, userInfo: [NSLocalizedDescriptionKey: message])
    }
}
