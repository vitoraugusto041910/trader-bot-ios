from PIL import Image, ImageDraw, ImageFilter
S = 1024
SS = 4  # supersampling
W = S * SS
bg = (6, 9, 12)
green = (0, 230, 118)
white = (245, 250, 248)

img = Image.new("RGB", (W, W), bg)

# brilho radial sutil atrás do emblema
glow = Image.new("RGB", (W, W), bg)
gd = ImageDraw.Draw(glow)
cx, cy = W // 2, int(W * 0.46)
for r in range(int(W * 0.46), 0, -8):
    t = 1 - r / (W * 0.46)
    col = (int(6 + 10 * t), int(9 + 46 * t), int(12 + 26 * t))
    gd.ellipse([cx - r, cy - r, cx + r, cy + r], fill=col)
glow = glow.filter(ImageFilter.GaussianBlur(40 * SS // 2))
img = Image.blend(img, glow, 0.9)

d = ImageDraw.Draw(img, "RGBA")

# grade discreta
for i in range(1, 8):
    x = int(W * i / 8)
    d.line([(x, 0), (x, W)], fill=(255, 255, 255, 10), width=2 * SS // 2)
    d.line([(0, x), (W, x)], fill=(255, 255, 255, 10), width=2 * SS // 2)

# velas ascendentes (candlesticks) ao fundo
candles = [
    (0.14, 0.80, 0.70, 0.86, 0.64),
    (0.24, 0.74, 0.62, 0.80, 0.56),
    (0.34, 0.70, 0.56, 0.76, 0.50),
    (0.66, 0.64, 0.46, 0.70, 0.40),
    (0.76, 0.58, 0.38, 0.64, 0.32),
    (0.86, 0.50, 0.28, 0.56, 0.22),
]
cw = int(W * 0.045)
for (x, bot, top, wick_b, wick_t) in candles:
    X = int(W * x)
    d.line([(X, int(W * wick_t)), (X, int(W * wick_b))], fill=green + (70,), width=int(W * 0.008))
    d.rounded_rectangle([X - cw // 2, int(W * top), X + cw // 2, int(W * bot)], radius=int(W * 0.008), fill=green + (60,))

# onda de pulso ascendente
pts = [(0.06, 0.84), (0.18, 0.78), (0.26, 0.81), (0.36, 0.68), (0.44, 0.72), (0.55, 0.58),
       (0.63, 0.62), (0.74, 0.46), (0.82, 0.50), (0.94, 0.30)]
P = [(int(W * x), int(W * y)) for x, y in pts]
wave_glow = Image.new("RGBA", (W, W), (0, 0, 0, 0))
wg = ImageDraw.Draw(wave_glow)
wg.line(P, fill=green + (200,), width=int(W * 0.030), joint="curve")
wave_glow = wave_glow.filter(ImageFilter.GaussianBlur(int(W * 0.018)))
img = Image.alpha_composite(img.convert("RGBA"), wave_glow)
d = ImageDraw.Draw(img, "RGBA")
d.line(P, fill=green + (235,), width=int(W * 0.014), joint="curve")
# seta no fim da onda
ex, ey = P[-1]
a = int(W * 0.035)
d.polygon([(ex + a * 0.2, ey - a * 0.9), (ex + a * 1.0, ey - a * 0.1), (ex - a * 0.4, ey + a * 0.3)], fill=green + (235,))

# emblema robô/terminal minimalista (estilo Grok): cabeça arredondada
hx0, hy0, hx1, hy1 = int(W * 0.27), int(W * 0.27), int(W * 0.73), int(W * 0.66)
# antena
ax = W // 2
d.line([(ax, hy0), (ax, int(W * 0.19))], fill=white + (255,), width=int(W * 0.014))
ar = int(W * 0.028)
ay = int(W * 0.175)
ant_glow = Image.new("RGBA", (W, W), (0, 0, 0, 0))
ag = ImageDraw.Draw(ant_glow)
ag.ellipse([ax - ar * 2, ay - ar * 2, ax + ar * 2, ay + ar * 2], fill=green + (180,))
ant_glow = ant_glow.filter(ImageFilter.GaussianBlur(int(W * 0.02)))
img = Image.alpha_composite(img, ant_glow)
d = ImageDraw.Draw(img, "RGBA")
d.ellipse([ax - ar, ay - ar, ax + ar, ay + ar], fill=green + (255,))

# sombra/brilho da cabeça
head_glow = Image.new("RGBA", (W, W), (0, 0, 0, 0))
hg = ImageDraw.Draw(head_glow)
hg.rounded_rectangle([hx0, hy0, hx1, hy1], radius=int(W * 0.11), outline=green + (220,), width=int(W * 0.02))
head_glow = head_glow.filter(ImageFilter.GaussianBlur(int(W * 0.025)))
img = Image.alpha_composite(img, head_glow)
d = ImageDraw.Draw(img, "RGBA")
# cabeça: preenchimento escuro com leve tom verde
d.rounded_rectangle([hx0, hy0, hx1, hy1], radius=int(W * 0.11), fill=(8, 16, 18, 245), outline=green + (255,), width=int(W * 0.018))
# "orelhas" laterais
ew = int(W * 0.025)
d.rounded_rectangle([hx0 - ew, int(W * 0.40), hx0 + ew // 3, int(W * 0.53)], radius=ew // 2, fill=green + (255,))
d.rounded_rectangle([hx1 - ew // 3, int(W * 0.40), hx1 + ew, int(W * 0.53)], radius=ew // 2, fill=green + (255,))

# visor escuro
vx0, vy0, vx1, vy1 = int(W * 0.315), int(W * 0.335), int(W * 0.685), int(W * 0.545)
d.rounded_rectangle([vx0, vy0, vx1, vy1], radius=int(W * 0.06), fill=(3, 6, 8, 255), outline=(0, 230, 118, 90), width=int(W * 0.005))

# olhos: barras verticais brancas brilhantes
eye_glow = Image.new("RGBA", (W, W), (0, 0, 0, 0))
eg = ImageDraw.Draw(eye_glow)
eyes = [(0.43, 0.385, 0.475, 0.495), (0.525, 0.385, 0.57, 0.495)]
for (x0, y0, x1, y1) in eyes:
    eg.rounded_rectangle([int(W * x0) - 10, int(W * y0) - 10, int(W * x1) + 10, int(W * y1) + 10], radius=int(W * 0.03), fill=green + (170,))
eye_glow = eye_glow.filter(ImageFilter.GaussianBlur(int(W * 0.018)))
img = Image.alpha_composite(img, eye_glow)
d = ImageDraw.Draw(img, "RGBA")
for (x0, y0, x1, y1) in eyes:
    d.rounded_rectangle([int(W * x0), int(W * y0), int(W * x1), int(W * y1)], radius=int(W * 0.022), fill=white + (255,))

# boca em forma de gráfico ascendente dentro da cabeça
mp = [(0.40, 0.615), (0.46, 0.595), (0.51, 0.605), (0.60, 0.565)]
MP = [(int(W * x), int(W * y)) for x, y in mp]
d.line(MP, fill=green + (255,), width=int(W * 0.012), joint="curve")

# texto minimalista "TB" no rodapé? evitamos texto para ficar limpo.

img = img.convert("RGB").resize((S, S), Image.LANCZOS)
img.save("TraderBot/Assets.xcassets/AppIcon.appiconset/AppIcon-1024.png", format="PNG", optimize=True)
print("saved")
