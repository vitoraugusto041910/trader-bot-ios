import UIKit

@main
final class AppDelegate: UIResponder, UIApplicationDelegate {
    var window: UIWindow?

    static let pitchBlack = UIColor(red: 6.0 / 255.0, green: 9.0 / 255.0, blue: 12.0 / 255.0, alpha: 1.0)

    func application(_ application: UIApplication,
                     didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        let window = UIWindow(frame: UIScreen.main.bounds)
        window.backgroundColor = AppDelegate.pitchBlack
        window.overrideUserInterfaceStyle = .dark
        window.rootViewController = TraderBotViewController()
        window.makeKeyAndVisible()
        self.window = window
        // v3.3.0: permite mostrar/ocultar as notificações locais conforme o app estar em primeiro plano.
        BackgroundKeeper.shared.installNotificationDelegate()
        return true
    }

    func applicationWillResignActive(_ application: UIApplication) {
        // Ao sair do primeiro plano, devolve o controle de brilho/bloqueio ao iOS.
        application.isIdleTimerDisabled = false
    }

    func application(_ app: UIApplication, open url: URL, options: [UIApplication.OpenURLOptionsKey: Any] = [:]) -> Bool {
        if let vc = window?.rootViewController as? TraderBotViewController {
            if url.scheme == "traderbot" {
                vc.handlePhantomRedirect(url)
            } else {
                vc.deliverNativeURL(url)
            }
            return true
        }
        if url.scheme == "traderbot" {
            PhantomWallet.shared.handleRedirect(url)
            return true
        }
        return false
    }

    func applicationDidBecomeActive(_ application: UIApplication) {
        if let vc = window?.rootViewController as? TraderBotViewController {
            vc.restoreKeepAwakeIfNeeded()
            vc.notifyAppResumed()
        }
    }
}
