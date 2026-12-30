import Foundation
import AVFoundation
import UserNotifications
import UIKit

/// v3.3.0 — Modo "🌙 Segundo plano" (iPhone).
///
/// Mantém o app vivo com a tela bloqueada tocando um ruído quase inaudível (−60 dB)
/// gerado em memória. Amostras zeradas com volume 0 podem ser tratadas pelo iOS como
/// "não está tocando", e aí o processo é suspenso.
/// A sessão de áudio usa .playback + .mixWithOthers, então não interrompe música/vídeo
/// de outros apps. NÃO usa MPNowPlayingInfoCenter nem MPRemoteCommandCenter, portanto
/// nenhum player aparece na tela bloqueada / Central de Controle.
///
/// Também envia notificações locais (tela bloqueada) quando o motor abre/fecha posições.
final class BackgroundKeeper: NSObject, UNUserNotificationCenterDelegate {

    static let shared = BackgroundKeeper()

    /// Preferência salva nativamente (o JS também guarda em localStorage e é a fonte da verdade ao abrir).
    private let enabledKey = "trader_bot_bg_mode_v1"

    private var player: AVAudioPlayer?
    private(set) var isEnabled = false
    private var observersInstalled = false
    private var delegateInstalled = false
    private var heartbeat: DispatchSourceTimer?
    private var bgTask: UIBackgroundTaskIdentifier = .invalid
    /// Chamado a cada batida nativa para o WebView rodar um ciclo mesmo com o JS suspenso.
    var onHeartbeat: (() -> Void)?
    private let beatKey = "trader_bot_bg_beats_v1"
    private let beatCountKey = "trader_bot_bg_beat_count_v1"

    private override init() {
        super.init()
    }

    // MARK: - Notificações: delegate (mostrar banner só com o app fora da tela)

    /// Define o delegate do centro de notificações (uma vez). Chamar no launch, na main thread.
    func installNotificationDelegate() {
        runOnMain { [weak self] in
            guard let self = self, !self.delegateInstalled else { return }
            UNUserNotificationCenter.current().delegate = self
            self.delegateInstalled = true
        }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter,
                                willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        runOnMain {
            if UIApplication.shared.applicationState == .active {
                // App aberto e visível: não mostra banner (evita spam enquanto o usuário olha a tela).
                completionHandler([])
            } else if #available(iOS 14.0, *) {
                completionHandler([.banner, .list, .sound])
            } else {
                completionHandler([.alert, .sound])
            }
        }
    }

    /// Pede permissão de notificação (.alert, .sound, .badge) se ainda não foi pedida.
    func requestNotificationAuthorization(completion: ((Bool) -> Void)? = nil) {
        let center = UNUserNotificationCenter.current()
        center.getNotificationSettings { settings in
            switch settings.authorizationStatus {
            case .notDetermined:
                center.requestAuthorization(options: [.alert, .sound, .badge]) { granted, _ in
                    completion?(granted)
                }
            case .denied:
                completion?(false)
            default:
                completion?(true)
            }
        }
    }

    /// Posta uma notificação local imediata (trigger nil). Se a permissão ainda não foi pedida, pede antes.
    func sendNotification(title: String, body: String) {
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanBody = body.trimmingCharacters(in: .whitespacesAndNewlines)
        if cleanTitle.isEmpty && cleanBody.isEmpty { return }
        installNotificationDelegate()
        let center = UNUserNotificationCenter.current()
        center.getNotificationSettings { [weak self] settings in
            switch settings.authorizationStatus {
            case .notDetermined:
                center.requestAuthorization(options: [.alert, .sound, .badge]) { granted, _ in
                    if granted { self?.postNotification(title: cleanTitle, body: cleanBody) }
                }
            case .denied:
                break
            default:
                self?.postNotification(title: cleanTitle, body: cleanBody)
            }
        }
    }

    private func postNotification(title: String, body: String) {
        let content = UNMutableNotificationContent()
        content.title = title
        content.body = body
        content.sound = .default
        let request = UNNotificationRequest(identifier: "traderbot-" + UUID().uuidString,
                                            content: content,
                                            trigger: nil)
        UNUserNotificationCenter.current().add(request, withCompletionHandler: nil)
    }

    // MARK: - Modo segundo plano (áudio silencioso)

    /// Liga o modo segundo plano. Retorna nil em caso de sucesso ou a mensagem de erro.
    @discardableResult
    func start() -> String? {
        installObserversIfNeeded()
        isEnabled = true
        UserDefaults.standard.set(true, forKey: enabledKey)
        let error = activateAndPlay()
        if error != nil {
            isEnabled = false
            UserDefaults.standard.set(false, forKey: enabledKey)
            return error
        }
        if player?.isPlaying != true {
            isEnabled = false
            UserDefaults.standard.set(false, forKey: enabledKey)
            return "O áudio de segundo plano não começou a tocar"
        }
        UserDefaults.standard.set(0, forKey: beatCountKey)
        UserDefaults.standard.set([Double](), forKey: beatKey)
        startHeartbeat()
        return nil
    }

    func audioPlaying() -> Bool {
        return player?.isPlaying == true
    }

    func heartbeatSummary() -> [String: Any] {
        let beats = UserDefaults.standard.array(forKey: beatKey) as? [Double] ?? []
        let last = beats.last ?? 0
        let age = last > 0 ? max(0, Date().timeIntervalSince1970 - last) : -1
        return [
            "playing": audioPlaying(),
            "beats": UserDefaults.standard.integer(forKey: beatCountKey),
            "last_age_s": age,
            "low_power": ProcessInfo.processInfo.isLowPowerModeEnabled
        ]
    }

    private func startHeartbeat() {
        heartbeat?.cancel()
        let timer = DispatchSource.makeTimerSource(queue: DispatchQueue.main)
        timer.schedule(deadline: .now() + 12, repeating: 12)
        timer.setEventHandler { [weak self] in
            self?.pulse()
        }
        heartbeat = timer
        timer.resume()
        pulse()
    }

    private func pulse() {
        guard isEnabled else { return }
        if player?.isPlaying != true {
            _ = activateAndPlay()
        }
        var beats = UserDefaults.standard.array(forKey: beatKey) as? [Double] ?? []
        beats.append(Date().timeIntervalSince1970)
        if beats.count > 40 { beats.removeFirst(beats.count - 40) }
        UserDefaults.standard.set(beats, forKey: beatKey)
        let total = UserDefaults.standard.integer(forKey: beatCountKey) + 1
        UserDefaults.standard.set(total, forKey: beatCountKey)
        if bgTask == .invalid {
            bgTask = UIApplication.shared.beginBackgroundTask(withName: "traderbot-bg-tick") { [weak self] in
                self?.endBgTask()
            }
        }
        onHeartbeat?()
        DispatchQueue.main.asyncAfter(deadline: .now() + 8) { [weak self] in
            self?.endBgTask()
        }
    }

    private func endBgTask() {
        guard bgTask != .invalid else { return }
        UIApplication.shared.endBackgroundTask(bgTask)
        bgTask = .invalid
    }

    /// Desliga o modo segundo plano e libera a sessão de áudio.
    func stop() {
        isEnabled = false
        UserDefaults.standard.set(false, forKey: enabledKey)
        heartbeat?.cancel()
        heartbeat = nil
        endBgTask()
        player?.stop()
        player = nil
        do {
            try AVAudioSession.sharedInstance().setActive(false, options: [.notifyOthersOnDeactivation])
        } catch {
            // A sessão pode já estar inativa ou ocupada por outro app: ignorar.
        }
    }

    /// Configura a sessão (.playback + .mixWithOthers), ativa e toca o WAV silencioso em loop.
    private func activateAndPlay() -> String? {
        let session = AVAudioSession.sharedInstance()
        do {
            try session.setCategory(.playback, mode: .default, options: [.mixWithOthers])
            try session.setActive(true)
        } catch {
            return "Falha ao ativar o áudio de segundo plano: " + error.localizedDescription
        }
        if player == nil {
            do {
                let p = try AVAudioPlayer(data: BackgroundKeeper.silentWAVData())
                p.numberOfLoops = -1
                p.volume = 1.0
                p.prepareToPlay()
                player = p
            } catch {
                return "Falha ao preparar o áudio silencioso: " + error.localizedDescription
            }
        }
        guard let p = player else { return "Áudio silencioso indisponível" }
        p.volume = 1.0
        p.numberOfLoops = -1
        if !p.isPlaying && !p.play() {
            return "Não foi possível iniciar o áudio silencioso"
        }
        return nil
    }

    /// Reativa a sessão e retoma o áudio se o modo estiver ligado.
    private func resumeIfEnabled() {
        guard isEnabled else { return }
        _ = activateAndPlay()
    }

    // MARK: - Observadores (interrupções, ciclo de vida, reset do servidor de mídia)

    private func installObserversIfNeeded() {
        runOnMain { [weak self] in
            guard let self = self, !self.observersInstalled else { return }
            self.observersInstalled = true
            let nc = NotificationCenter.default
            nc.addObserver(self, selector: #selector(BackgroundKeeper.handleInterruption(_:)),
                           name: AVAudioSession.interruptionNotification, object: nil)
            nc.addObserver(self, selector: #selector(BackgroundKeeper.handleMediaReset(_:)),
                           name: AVAudioSession.mediaServicesWereResetNotification, object: nil)
            nc.addObserver(self, selector: #selector(BackgroundKeeper.handleAppLifecycle(_:)),
                           name: UIApplication.didEnterBackgroundNotification, object: nil)
            nc.addObserver(self, selector: #selector(BackgroundKeeper.handleAppLifecycle(_:)),
                           name: UIApplication.willEnterForegroundNotification, object: nil)
            nc.addObserver(self, selector: #selector(BackgroundKeeper.handleAppLifecycle(_:)),
                           name: UIApplication.didBecomeActiveNotification, object: nil)
        }
    }

    @objc private func handleInterruption(_ notification: Notification) {
        guard let raw = notification.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
              let type = AVAudioSession.InterruptionType(rawValue: raw) else { return }
        // Ligação, Siri, alarme etc. terminaram: volta a tocar se o modo estiver ligado.
        if type == .ended {
            runOnMain { [weak self] in self?.resumeIfEnabled() }
        }
    }

    @objc private func handleMediaReset(_ notification: Notification) {
        runOnMain { [weak self] in
            guard let self = self else { return }
            self.player = nil
            self.resumeIfEnabled()
        }
    }

    @objc private func handleAppLifecycle(_ notification: Notification) {
        runOnMain { [weak self] in self?.resumeIfEnabled() }
    }

    // MARK: - WAV silencioso em memória

    /// WAV PCM de 1 segundo, 8000 Hz, mono, 16-bit, com ruído perto de −60 dB.
    static func silentWAVData() -> Data {
        let sampleRate: UInt32 = 8000
        let channels: UInt16 = 1
        let bitsPerSample: UInt16 = 16
        let seconds: UInt32 = 1
        let bytesPerSample = UInt32(channels) * UInt32(bitsPerSample / 8)
        let dataSize = sampleRate * bytesPerSample * seconds

        var data = Data()
        func ascii(_ s: String) { data.append(contentsOf: Array(s.utf8)) }
        func u32(_ v: UInt32) {
            data.append(UInt8(v & 0xff))
            data.append(UInt8((v >> 8) & 0xff))
            data.append(UInt8((v >> 16) & 0xff))
            data.append(UInt8((v >> 24) & 0xff))
        }
        func u16(_ v: UInt16) {
            data.append(UInt8(v & 0xff))
            data.append(UInt8((v >> 8) & 0xff))
        }
        ascii("RIFF")
        u32(36 + dataSize)
        ascii("WAVE")
        ascii("fmt ")
        u32(16)                                   // tamanho do bloco fmt
        u16(1)                                    // PCM
        u16(channels)
        u32(sampleRate)
        u32(sampleRate * bytesPerSample)          // byte rate
        u16(UInt16(bytesPerSample))               // block align
        u16(bitsPerSample)
        ascii("data")
        u32(dataSize)
        var seed: UInt32 = 0xA341316C
        let samples = Int(dataSize / 2)
        for _ in 0..<samples {
            seed = seed &* 1664525 &+ 1013904223
            // amplitude ~33/32767 ≈ −60 dB
            let sample = Int16(Int(seed % 67) - 33)
            u16(UInt16(bitPattern: sample))
        }
        return data
    }

    // MARK: - Util

    private func runOnMain(_ block: @escaping () -> Void) {
        if Thread.isMainThread {
            block()
        } else {
            DispatchQueue.main.async(execute: block)
        }
    }
}
