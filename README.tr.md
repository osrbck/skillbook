# skillbook

<p align="center">
  <img src="docs/skillbook.png" alt="skillbook: yapay zekâ kodlama ajanları için açık kaynak skill'ler (agentack, gitcommit, deepsearch, worklog); Claude Code, Codex, Antigravity ve Kiro için" width="100%">
</p>

Yapay zekâ kodlama ajanları için açık kaynak skill koleksiyonu. Her skill, açık
[Agent Skills](https://agentskills.io) formatında bir `SKILL.md` içeren bir klasördür; bu sayede
aynı skill **Claude Code**, **Codex**, **Antigravity** ve **Kiro**'da çalışır. Buradaki her skill dördü için yazılır ve
ajanın çalıştığı her yerde çalışır: masaüstü uygulaması, IDE ya da CLI.

> 🇬🇧 English: [README.md](README.md)

## Skill'ler

| Skill | Ne yapar | Komut |
|---|---|---|
| [**agentack**](skills/agentack/) | Her dilde ve mimaride full stack işler için conductor: projeyi bir kez okur, her görevi boyutlandırır ve Claude, Codex, Antigravity, Cursor, Kiro ve OpenCode arasında en küçük uzman ajan ekibine yönlendirir; contract ve review kapıları vardır. | `/agentack` |
| [**gitcommit**](skills/gitcommit/) | Çalışma klasöründeki değişiklikleri tek komutla birkaç temiz commit'e çevirir ve push'lar: amaca göre gruplar, deponun kendi kuralına ve diline uygun kısa mesajlar yazar, yalnızca senin adını kullanır (ortak yazar ya da yapay zekâ satırı yok), gizli anahtarları ve çöpleri dışarıda bırakır. Mesajları sağlayıcının en küçük güncel modeli yazar, bu yüzden çok az token harcar. Her git sunucusuyla çalışır. | `/gitcommit` |
| [**deepsearch**](skills/deepsearch/) | Bir konuyu ajan ekibiyle araştırır: oturumun soruyu kurar, her araştırmacıya bir persona ve bir açı verir; araştırmacılar elindeki CLI'lar üzerinden webde paralel çalışır, en güçlü modeldeki hakem kaynakları kontrol edip tutmayanı geri gönderir, ayakta kalanlar kaynaklı tek bir belgeye dönüşür. Ekibin büyüklüğünü ve gücünü derece (`low`, `medium`, `hard`) belirler. | `/deepsearch` |
| [**worklog**](skills/worklog/) | Belirli bir zaman aralığındaki yerel AI kodlama oturumlarını tarar ve yapılan işi proje bazında, süre tahminleri, commit'ler ve issue anahtarlarıyla raporlar. | `/worklog` |

Her skill'in klasöründe kendi README'si ve katkı notları var. Dördü de tek bir sürüm taşır:
skillbook'un sürümü. Her birinde neyin değiştiği [CHANGELOG.md](CHANGELOG.md) dosyasında yazar.
Ne kadar iyi çalıştıkları [eval/](eval/README.md) altında ölçüldü; küçük bir ölçümdür, sınırları
da orada yazılıdır.

## Kurulum

skillbook, skill'leri içinde taşıyan tek ve küçük bir programdır. Kurulum, bu programı edinip
`skillbook install` çalıştırmaktan ibarettir; program skill'leri ajanlarının klasörlerine
kopyalar. Programı edinmenin iki yolu var; ikisi de aynı programı kurar ve aynı sonucu verir,
makinene uyanı seç:

| | [npm](#1-yol-npm) | [Tek satır, Node'suz](#2-yol-tek-satır-nodejs-gerekmez) |
|---|---|---|
| Komut | `npx @osrbck/skillbook install` | `curl … \| sh` (macOS, Linux) · `irm … \| iex` (Windows) |
| Gereken | Node.js 16 ya da üstü | hiçbir şey: `curl` ya da `wget`, Windows'ta PowerShell sistemle gelir |
| Her sistemde aynı komut | evet | macOS ve Linux için bir, Windows için bir komut |
| Nereden indirir | npm kayıt defteri | GitHub sürümleri, `SHA256SUMS` ile doğrulanır |

Klonlamak ya da derlemek gerekmez; ne kurulum ne de herhangi bir skill makinede Python, Node ya
da başka bir çalışma ortamı ister: her skill'in yardımcısı programın parçasıdır.

### Başlamadan önce

- **Bir ajan:** Claude Code, Codex, Antigravity ya da Kiro; klasörü oluşsun diye en az bir kez
  açılmış olmalı (skillbook ajanı böyle bulur).
- **git**, `gitcommit` skill'i için; `worklog` ve `agentack` de varsa kullanır.
- **Linux, macOS ve Windows** için, her biri **x86-64 ve arm64** olmak üzere derlenmiş sürüm var
  (Apple silicon, Arm üzerinde Windows, Raspberry Pi ve diğer 64 bit Arm Linux dahil).

### 1. yol: npm

1. Bir terminal aç (Windows'ta PowerShell ya da Komut İstemi).
2. Şunu çalıştır:

   ```bash
   npx @osrbck/skillbook install
   ```

   İlk seferde npm paketi indirmek için izin ister; `y` yaz.
3. Çıktıyı oku: her skill ve ajan için bir `installed:` satırı görürsün.
4. Ajanını yeniden başlat ve `/gitcommit` yaz (ya da başka bir skill'in komutunu).

`skillbook` kalıcı bir komut olsun istersen global kur:

```bash
npm install -g @osrbck/skillbook
skillbook install
```

npm paketi küçük bir başlatıcıdır. Programın kendisi, sistemine ait isteğe bağlı bir bağımlılıktan
gelir; bu yüzden kurulum betiği çalışmaz ve npm kayıt defteri dışından hiçbir şey indirilmez.

### 2. yol: tek satır, Node.js gerekmez

**macOS ve Linux** (Windows'ta Git Bash ve WSL de olur):

1. Bir terminal aç.
2. Şunu çalıştır:

   ```bash
   curl -fsSL https://raw.githubusercontent.com/osrbck/skillbook/main/install.sh | sh
   ```

3. Ajanını yeniden başlat ve `/gitcommit` yaz.

**Windows:**

1. PowerShell'i aç (Başlat → "PowerShell" yaz). Yönetici olarak açmak gerekmez.
2. Şunu çalıştır:

   ```powershell
   irm https://raw.githubusercontent.com/osrbck/skillbook/main/install.ps1 | iex
   ```

3. Ajanını yeniden başlat ve `/gitcommit` yaz.

Betik sistemini ve işlemcini belirler, uygun derlemeyi
[son sürümden](https://github.com/osrbck/skillbook/releases/latest) indirir, sürümün
`SHA256SUMS` dosyasıyla doğrular ve `skillbook install` çalıştırır. Kısa bir betiktir; istersen
çalıştırmadan önce [install.sh](install.sh) ya da [install.ps1](install.ps1) dosyasını oku.

### Skill ve ajan seçmek

Argüman vermezsen tüm skill'ler, makinede bulunan tüm ajanlara kurulur. Yalnızca bazılarını
kurmak için skill adlarını, nereye kurulacağını söylemek için ajan bayraklarını ekle:

| Ne kurulacak | npm | macOS, Linux | Windows PowerShell |
|---|---|---|---|
| her şey, bulunan ajanlara | `npx @osrbck/skillbook install` | `curl -fsSL <url>/install.sh \| sh` | `irm <url>/install.ps1 \| iex` |
| bazı skill'ler | `npx @osrbck/skillbook install gitcommit worklog` | `curl -fsSL <url>/install.sh \| sh -s -- gitcommit worklog` | `& ([scriptblock]::Create((irm <url>/install.ps1))) gitcommit worklog` |
| dört ajanın hepsine | `npx @osrbck/skillbook install --all` | `curl -fsSL <url>/install.sh \| sh -s -- --all` | `& ([scriptblock]::Create((irm <url>/install.ps1))) --all` |
| tek skill, tek ajan | `npx @osrbck/skillbook install gitcommit --codex` | `curl -fsSL <url>/install.sh \| sh -s -- gitcommit --codex` | `& ([scriptblock]::Create((irm <url>/install.ps1))) gitcommit --codex` |

`<url>`: `https://raw.githubusercontent.com/osrbck/skillbook/main`

| Bayrak | Kurulduğu yer |
|---|---|
| *(yok)* | klasörü bu makinede bulunan her ajan (hiçbiri yoksa Claude Code) |
| `--claude` | `~/.claude/skills/<skill>` (`CLAUDE_CONFIG_DIR`'e uyar) |
| `--codex` | `~/.codex/skills/<skill>` (`CODEX_HOME`'a uyar) |
| `--agy` | `~/.gemini/config/skills/<skill>` (Antigravity uygulama, IDE ve CLI) |
| `--kiro` | `~/.kiro/skills/<skill>` (Kiro IDE ve CLI; `KIRO_HOME`'a uyar) |
| `--all` | dördü birden |

Windows'ta `~`, kullanıcı klasöründür: `C:\Users\<adın>`.

### Kurulumdan sonra makinende ne olur

| Yol | Ne olduğu |
|---|---|
| `~/.skillbook/bin/skillbook` (Windows'ta `skillbook.exe`) | program: hem kurulum aracı hem skill'lerin çağırdığı yardımcı |
| `<ajan klasörü>/skills/<skill>/` | her skill: `SKILL.md` dosyası ve okuduğu dosyalar |

Başka hiçbir şeye dokunulmaz: `PATH` değişmez, servis kurulmaz, yönetici yetkisi istenmez.
Skill'ler programı tam yoluyla çağırır; npm önbelleği temizlense ya da indirilen dosya silinse de
çalışmaya devam ederler. `SKILLBOOK_HOME`, `~/.skillbook` klasörünü başka yere taşır. Sadece
skill'in kendisi kopyalanır; README ve changelog'lar repoda kalır.

Hangi yolla kurmuş olursan ol, program bundan sonra doğrudan kullanılabilir:

```bash
~/.skillbook/bin/skillbook list                      # bu sürümdeki skill'ler
~/.skillbook/bin/skillbook install worklog --codex   # indirmeden yenisini kur
~/.skillbook/bin/skillbook version
```

PowerShell'de: `& "$HOME\.skillbook\bin\skillbook.exe" list`.

### Güncelleme

Kurulumu yeniden çalıştır; programı ve skill'leri son sürümle değiştirir.

| Nasıl kurduysan | Böyle güncelle |
|---|---|
| npm | `npx @osrbck/skillbook@latest install` (global: `npm install -g @osrbck/skillbook@latest`, sonra `skillbook install`) |
| tek satır | aynı `curl` ya da `irm` satırı |

Son sürüm yerine belirli bir sürümü kurmak için:

```bash
npx @osrbck/skillbook@0.3.0 install
curl -fsSL https://raw.githubusercontent.com/osrbck/skillbook/main/install.sh | SKILLBOOK_VERSION=v0.3.0 sh
```

```powershell
$env:SKILLBOOK_VERSION = 'v0.3.0'; irm https://raw.githubusercontent.com/osrbck/skillbook/main/install.ps1 | iex
```

### Kaldırma

```bash
~/.skillbook/bin/skillbook uninstall            # tüm skill'ler, dört ajandan da
~/.skillbook/bin/skillbook uninstall worklog    # tek skill
```

npm ile `npx @osrbck/skillbook uninstall` aynı işi yapar. Programı da kaldırmak için
`~/.skillbook` klasörünü sil (global kurduysan `npm uninstall -g @osrbck/skillbook` de çalıştır).

### Diğer yollar

- **Kendin indir.** [Sürümler sayfasından](https://github.com/osrbck/skillbook/releases)
  sistemine ait dosyayı al (`skillbook-<os>-<arch>`, Windows'ta `.exe` ile), macOS ve Linux'ta
  çalıştırılabilir yap (`chmod +x skillbook-darwin-arm64`) ve `install` ile çalıştır. Tarayıcıyla
  indirilen dosya imzalı değildir; Windows SmartScreen ve macOS Gatekeeper çalıştırmadan önce
  sorabilir.
- **Başka bir skill kurucusuyla ya da elle.** [`skills/`](skills/) altındaki her klasör standart
  bir Agent Skill'dir; GitHub'dan skill kopyalayan bir araç da kurabilir. Böyle bir araç programı
  getirmez: onu bir kez `npm install -g @osrbck/skillbook` ile kur. Program eksikse skill bunu
  söyler.
- **Go ile** (1.26 ya da üstü): `go install github.com/osrbck/skillbook/cmd/skillbook@latest`, sonra
  `skillbook install`.

### İndirileni doğrulama

Kurulum betikleri indirilen dosyayı sürümün `SHA256SUMS` dosyasıyla karşılaştırır. v0.5.0'dan
itibaren her dosya, nerede derlendiğini gösteren imzalı bir belge de taşır.
[GitHub CLI](https://cli.github.com) ile kontrol etmek için:

```bash
gh attestation verify skillbook-linux-amd64 --repo osrbck/skillbook
```

### Bir şey ters giderse

| Gördüğün | Ne yapmalı |
|---|---|
| Ajan `/gitcommit` komutunu tanımıyor | Ajanı yeniden başlat. Yine tanımıyorsa skill başka bir ajanın klasörüne gitmiştir: kurulumu o ajanın bayrağıyla yeniden çalıştır, örneğin `--claude`. |
| Kullandığın bir ajana hiçbir şey kurulmadı | Klasörü henüz yoktu. Ajanı bir kez aç ya da adını ver: `--codex`, `--agy`, `--kiro`, `--all`. |
| npm: `the build for … is not installed` | npm başlatıcıyı kurarken programı indirememiş ya da isteğe bağlı bağımlılıkları atlaması söylenmiş (`--omit=optional` ya da `.npmrc` içinde `optional=false`). Baştan kur: `npm uninstall -g @osrbck/skillbook && npm install -g @osrbck/skillbook`. Ya da 2. yolu kullan. |
| Şirket proxy'si arkasında indirme başarısız | 1. yol npm kayıt defterinden, 2. yol GitHub'dan indirir; ağının izin verdiğini kullan. |
| Windows Defender (ya da başka bir antivirüs) `skillbook.exe` dosyasını sildi, örneğin `Trojan:Win32/Bearfoos.A!ml` adıyla, ve skill programın eksik olduğunu söylüyor | Yanlış alarm: program henüz imzalı değil ve `!ml` ile biten adlar bilinen bir zararlıyla eşleşme değil, makine öğrenmesi modelinin tahminidir. Emin olmak istersen dosyayı doğrula (aşağıda "İndirileni doğrulama"). Sonra Windows Güvenliği → Virüs ve tehdit koruması → Koruma geçmişi'ni aç, kaydı seç, Eylemler → İzin ver de ve kurulumu yeniden çalıştır. Defender'ın verdiği adla birlikte [bildirirsen](https://github.com/osrbck/skillbook/issues) seviniriz. |
| `the download does not match its checksum` | İndirme yarıda kesilmiş ya da yolda değişmiş. Komutu yeniden çalıştır; tekrarlarsa [issue aç](https://github.com/osrbck/skillbook/issues). |
| `no build for …` | Sistemin altı derlemeden biri değil. Go kuruluysa yukarıdaki `go install` yolunu kullan. |

## Repo yapısı

```
skillbook/
├── install.sh, install.ps1     # bu sisteme uygun programı indirir ve `skillbook install`'u çalıştırır
├── npm/                        # npm paketi: aynı programın başlatıcısı
├── cmd/skillbook/              # tek program: kurulum aracı ve skill'lerin yardımcıları
├── internal/<skill>/           # bir skill'in yardımcısı (Go), testleriyle
├── internal/provider/          # sağlayıcı CLI'ları: bulur, modellerini listeler, küçük modeline sorar
├── internal/installer/         # `skillbook install` ve `uninstall`
├── embed.go                    # skills/ klasörünü programın içine gömer
├── skills/
│   └── <skill>/
│       ├── SKILL.md            # zorunlu: name + description frontmatter, ardından talimatlar
│       ├── references/ …       # isteğe bağlı: skill'in okuduğu dosyalar (referanslar, roller, şablonlar)
│       └── README.md           # sadece repoda: GitHub'da görünen doküman
├── docs/<skill>/               # görseller ve diğer doküman dosyaları
├── eval/                       # skill'lerin küçük bir ölçümü ve sonuçları
├── template/                   # yeni skill için başlangıç şablonu
└── scripts/
    ├── validate.py             # her skill'in yapısını kontrol eder (CI'da çalışır)
    └── npm-build.mjs           # sürüm ikililerinden npm paketlerini üretir
```

## Geliştirme

```bash
go test ./...                                             # program: kurulum aracı ve tüm yardımcılar
go run ./cmd/skillbook install gitcommit --claude         # çalışma kopyandan kur
python3 scripts/validate.py                               # tüm skill'lerin yapısı ve frontmatter'ı
```

Sürümü `release` iş akışı çıkarır: bir etiket gönder (`v1.2.3`) ya da Actions sayfasından sürüm
numarasıyla başlat. Altı ikili dosyayı ve sağlama toplamlarını GitHub sürümü olarak yayımlar
(kurulum betikleri bunları indirir), aynı ikilileri de npm paketleri olarak. Ayrıntılar ve bir
kerelik npm kurulumu [CONTRIBUTING.md](CONTRIBUTING.md#releasing) içinde.

Yeni bir skill eklemek mi istiyorsun? [CONTRIBUTING.md](CONTRIBUTING.md)'ye bak.

## Lisans

[MIT](LICENSE). skillbook bir topluluk projesidir; Anthropic, OpenAI, Google, Cursor veya AWS ile
bağlantılı değildir.
