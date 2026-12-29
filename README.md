# Trader Bot — app nativo para iPhone (iOS)

Aplicativo **nativo de iOS** (Swift + WKWebView em tela cheia, sem barra do Safari) com o mesmo visual escuro do vídeo e o mesmo motor de simulação do **SolanaTrader-v2.exe**.

- **Nome na tela inicial:** Trader Bot
- **Bundle ID:** `com.vitor.traderbot`
- **iOS mínimo:** 15.0 (iPhone)
- **Modo:** `SIMULAÇÃO · PAPER` com **US$ 100 fictícios**, e **Operação Real** com Capital.com direto no iPhone. A v4.7.0 adiciona uma ponte nativa genérica, para recursos novos poderem chegar só pelo HTML, e uma fonte AltStore para atualizar o IPA em um toque: `https://raw.githubusercontent.com/vitoraugusto041910/trader-bot-ios/main/altstore-source.json`.

## O que tem no app

- Botão **▶ Iniciar bot / ⏸ Pausar bot** (abre **pausado**).
- Universo: **Memecoins** (padrão: WIF, FARTCOIN, BOME, BONK, POPCAT, MEW) · **Majors** (SOL, JUP, BONK, RAY) · **Todos**.
- Estratégias: **Meme Sniper (1h)** (padrão), **Rápido (1m)** e **RG2 (15m)**.
  - Meme Sniper 1h = regras vencedoras `MS2d_BO20_RelaxedSOL`: filtro de spread ao vivo da Jupiter ≤ 0,30%, trava de tendência da SOL 1h, rompimento de 20h + volume ≥ 1,6× média, stop −4,5%, SL móvel ativa em +4% seguindo 3% abaixo do pico, máximo 48h.
- Preços reais da **Jupiter** (Price v3 + cotação Swap v1 com spread/taxa) e velas da **GeckoTerminal**.
- Compra de teste **⚡ Comprar $PAR**, **Fechar** em cada posição e **Reset $100**.
- Saldo, posições, trades, contadores, modo e universo ficam salvos no iPhone (UserDefaults) ao fechar e reabrir.
- A tela fica acesa enquanto o bot está operando em primeiro plano.

> **Importante (iOS):** a Apple suspende apps quando você bloqueia a tela ou troca de app. O bot continua de onde parou quando você reabre, mas não opera com o app fechado.

## Estrutura

```
trader-bot-ios/
├── project.yml                         # especificação do XcodeGen
├── .github/workflows/build-ipa.yml     # compila o TraderBot.ipa no macOS do GitHub
├── README.md
└── TraderBot/
    ├── TraderBotApp.swift              # AppDelegate (fundo preto, tela ativa)
    ├── WebViewBridge.swift             # WKWebView + proxy HTTP nativo + UserDefaults
    ├── CapitalClient.swift             # Capital.com via URLSession + Keychain (v4.5.0)
    ├── Info.plist
    ├── Resources/index.html            # interface + motor de simulação
    └── Assets.xcassets/
        ├── AppIcon.appiconset/AppIcon-1024.png
        └── LaunchBackground.colorset/
```

## 1. Gerar o `TraderBot.ipa` pelo GitHub Actions

1. Crie um repositório vazio no GitHub (pode ser privado).
2. Envie **todo o conteúdo** desta pasta para a branch `main` (incluindo a pasta oculta `.github`).
3. No GitHub, abra a aba **Actions**. Se pedir, clique em **I understand… enable workflows**.
4. O workflow **Build TraderBot IPA** roda sozinho no push (ou clique em **Run workflow**).
5. Quando ficar verde (✓), abra a execução e baixe o artefato **TraderBot-ipa** (um `.zip`). Extraia para obter o **`TraderBot.ipa`**.

## 2. Instalar no iPhone pelo Sideloadly (Windows)

1. Instale o **Sideloadly** (sideloadly.io) e, se ainda não tiver, o **iTunes** e o **iCloud** da Apple (as versões baixadas do site da Apple, não da Microsoft Store).
2. Conecte o iPhone ao PC pelo cabo USB, desbloqueie e toque em **Confiar** neste computador.
3. Abra o Sideloadly e arraste o **`TraderBot.ipa`** para a janela.
4. Escolha seu iPhone, digite seu **Apple ID** comum e clique em **Start**. Digite a senha quando pedir (a Apple usa isso só para assinar o app).
5. No iPhone, vá em **Ajustes → Geral → VPN e Gerenciamento de Dispositivo**, toque no seu Apple ID e em **Confiar**.
6. No iOS 16 ou mais novo, ative também **Ajustes → Privacidade e Segurança → Modo de Desenvolvedor** (o iPhone reinicia).
7. Abra o **Trader Bot** na tela inicial e toque em **▶ Iniciar bot**.

### Renovação a cada 7 dias

Com Apple ID gratuito, o app vale **7 dias**. O Sideloadly pode renovar automaticamente pelo Wi-Fi quando o iPhone e o PC estão na mesma rede (opção de auto-refresh / Sideloadly daemon), sem apagar seus dados.
