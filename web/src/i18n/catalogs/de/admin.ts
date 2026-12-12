import type { TranslationCatalog } from "../catalog"

export const ADMIN_MESSAGES = {
  "Add hashtag": "Hashtag hinzufügen",
  "Add tier": "Stufe hinzufügen",
  "Add webhook": "Webhook hinzufügen",
  Admin: "Admin",
  Administration: "Administration",
  Advanced: "Erweitert",
  "Alloy default": "Alloy-Standard",
  "alloy-ml {version}": "alloy-ml {version}",
  "Also read claims from the user info endpoint.":
    "Liest Claims auch vom User-Info-Endpunkt.",
  "Announce published clips to Discord or your own endpoint.":
    "Kündige veröffentlichte Clips auf Discord oder deinem eigenen Endpunkt an.",
  "Announces public clips once per webhook. Authors can opt out.":
    "Kündigt öffentliche Clips einmal pro Webhook an. Autoren können das abwählen.",
  "Apple VideoToolbox": "Apple VideoToolbox",
  "Applies to new accounts and future upload links.":
    "Gilt für neue Konten und künftige Upload-Links.",
  "Applies to new uploads, edits, and queued screenshots.":
    "Gilt für neue Uploads, Bearbeitungen und wartende Screenshots.",
  "Applies to the Alloy theme for everyone on this server.":
    "Gilt für das Alloy-Theme für alle auf diesem Server.",
  Audio: "Audio",
  "Audio bitrate": "Audio-Bitrate",
  Authentication: "Authentifizierung",
  "Authorization URL": "Autorisierungs-URL",
  "Avatar URL imported if none is set.":
    "Avatar-URL, die importiert wird, falls kein Avatar gesetzt ist.",
  "Avatar claim": "Avatar-Claim",
  "Avatar size (MiB)": "Avatar-Größe (MiB)",
  Ban: "Sperren",
  "Ban user": "Nutzer sperren",
  "Ban {username}?": "{username} sperren?",
  Banned: "Gesperrt",
  Branding: "Branding",
  "Callback URL": "Callback-URL",
  "Check again": "Erneut prüfen",
  Checked: "Geprüft",
  "Checking...": "Wird geprüft...",
  Classifier: "Klassifikator",
  "Classifier URL": "Klassifikator-URL",
  "Client ID": "Client-ID",
  "Client secret": "Client-Secret",
  "Client secret basic": "Client Secret Basic",
  "Client secret post": "Client Secret Post",
  "Clip announcement queued": "Clip-Ankündigung eingereiht",
  Codec: "Codec",
  "Codec & encoding": "Codec & Kodierung",
  "Copy callback URL": "Callback-URL kopieren",
  "Couldn't check the classifier": "Klassifikator konnte nicht geprüft werden",
  "Couldn't copy callback URL": "Callback-URL konnte nicht kopiert werden",
  "Couldn't create the link": "Link konnte nicht erstellt werden",
  "Couldn't create webhook": "Webhook konnte nicht erstellt werden",
  "Couldn't delete webhook": "Webhook konnte nicht gelöscht werden",
  "Couldn't detect encoders": "Encoder konnten nicht erkannt werden",
  "Couldn't load SteamGridDB artwork":
    "SteamGridDB-Bilder konnten nicht geladen werden",
  "Couldn't load accounts": "Konten konnten nicht geladen werden",
  "Couldn't load more users": "Weitere Nutzer konnten nicht geladen werden",
  "Couldn't load webhooks": "Webhooks konnten nicht geladen werden",
  "Couldn't load {model}": "{model} konnte nicht geladen werden",
  "Couldn't reach the classifier": "Klassifikator nicht erreichbar",
  "Couldn't reannounce clip": "Clip konnte nicht erneut angekündigt werden",
  "Couldn't remove from queue":
    "Eintrag konnte nicht aus der Warteschlange entfernt werden",
  "Couldn't remove user": "Nutzer konnte nicht entfernt werden",
  "Couldn't save webhook": "Webhook konnte nicht gespeichert werden",
  "Couldn't send test": "Test konnte nicht gesendet werden",
  "Couldn't update authentication":
    "Authentifizierung konnte nicht aktualisiert werden",
  "Couldn't update backdrop": "Hintergrund konnte nicht aktualisiert werden",
  "Couldn't update user": "Nutzer konnte nicht aktualisiert werden",
  "Couldn't update webhook": "Webhook konnte nicht aktualisiert werden",
  "Couldn't verify the setup token": "Setup-Token konnte nicht geprüft werden",
  "Create a one-time link to register an account with a passkey.":
    "Erstellt einen Einmallink zum Registrieren eines Kontos mit Passkey.",
  "Create a passkey link for {username}?":
    "Passkey-Link für {username} erstellen?",
  "Create accounts": "Konten erstellen",
  "Create an account on first sign-in. When off, only linked accounts can sign in.":
    "Legt beim ersten Anmelden ein Konto an. Wenn aus, können sich nur verknüpfte Konten anmelden.",
  "Create link": "Link erstellen",
  "Create passkey link": "Passkey-Link erstellen",
  "Create the admin account": "Admin-Konto erstellen",
  "Customizations stop automatic SteamGridDB updates for this game.":
    "Anpassungen stoppen automatische SteamGridDB-Aktualisierungen für dieses Spiel.",
  "Decoding and scaling always run on the CPU.":
    "Dekodierung und Skalierung laufen immer auf der CPU.",
  "Default ({codec})": "Standard ({codec})",
  "Default for all renditions; individual tiers can override it.":
    "Standard für alle Qualitätsstufen; einzelne Stufen können ihn überschreiben.",
  "Default storage quota (GiB)": "Standard-Speicherkontingent (GiB)",
  "Delete this game?": "Dieses Spiel löschen?",
  "Delete this webhook?": "Diesen Webhook löschen?",
  "Delete user": "Nutzer löschen",
  "Delete webhook": "Webhook löschen",
  "Delete {username}?": "{username} löschen?",
  "Delivered {time}": "Zugestellt {time}",
  "Demote yourself from the profile page after promoting another admin first.":
    "Stuf dich selbst auf der Profilseite herab, nachdem du zuerst einen anderen Admin befördert hast.",
  Detected: "Erkannt",
  "Detecting...": "Wird erkannt …",
  "Disable Link": "Link deaktivieren",
  Discord: "Discord",
  "Display name": "Anzeigename",
  "Downloading {model}…": "{model} wird heruntergeladen…",
  "Edit game": "Spiel bearbeiten",
  "Edit user": "Nutzer bearbeiten",
  "Edit user accounts, roles, and moderation state.":
    "Bearbeite Nutzerkonten, Rollen und Moderationsstatus.",
  "Edit webhook": "Webhook bearbeiten",
  Encoding: "Wird kodiert",
  "Encoding {tier} ({index}/{count})": "{tier} wird codiert ({index}/{count})",
  "Endpoint URL": "Endpunkt-URL",
  "Enter a full URL, such as http://127.0.0.1:3003.":
    "Gib eine vollständige URL ein, etwa http://127.0.0.1:3003.",
  "Enter a Hugging Face repository or a model name.":
    "Gib ein Hugging-Face-Repository oder einen Modellnamen ein.",
  "Enter a VA-API render node path.": "Gib einen VA-API-Render-Node-Pfad an.",
  "Enter a positive quota, or leave it empty, and an upload link lifetime from {min} to {max} minutes.":
    "Gib ein positives Kontingent ein oder lass es leer, und eine Gültigkeit für Upload-Links von {min} bis {max} Minuten.",
  "Enter positive limits up to {size} MiB or {pixels} megapixels.":
    "Gib positive Limits bis zu {size} MiB oder {pixels} Megapixeln ein.",
  "Enter the repository as owner/name, not its web address.":
    "Gib das Repository als owner/name ein, nicht seine Webadresse.",
  "Existing clips re-encode in the background.":
    "Vorhandene Clips werden im Hintergrund neu codiert.",
  FFmpeg: "FFmpeg",
  Fade: "Ausblendung",
  "Failed to load users": "Nutzer konnten nicht geladen werden",
  "Failed {time}": "Fehlgeschlagen {time}",
  "Fetch user info": "Nutzerinfos abrufen",
  Fluxer: "Fluxer",
  "Game artwork size (MiB)": "Spielgrafik-Größe (MiB)",
  "Game suggestions": "Spielvorschläge",
  Generic: "Generisch",
  "H.264 (AVC)": "H.264 (AVC)",
  "HEVC (H.265)": "HEVC (H.265)",
  "Hardware acceleration": "Hardware-Beschleunigung",
  Hashtags: "Hashtags",
  Height: "Höhe",
  "Height must be an even number from 144 to 4320.":
    "Die Höhe muss eine gerade Zahl von 144 bis 4320 sein.",
  "Hugging Face repo (owner/name[@revision]) or a local model name.":
    "Hugging-Face-Repo (owner/name[@revision]) oder lokaler Modellname.",
  Icon: "Symbol",
  "Includes avatars synced from sign-in providers.":
    "Gilt auch für Avatare von Anmeldeanbietern.",
  "Intel Quick Sync": "Intel Quick Sync",
  "Invalid quota": "Ungültiges Kontingent",
  "Invalid registration request.": "Ungültige Registrierungsanfrage.",
  "Invite link": "Einladungslink",
  "Invite someone": "Jemanden einladen",
  "Issuer URL": "Aussteller-URL",
  "It stops receiving announcements. Clips it already received are not re-sent if you add it back.":
    "Er erhält keine Ankündigungen mehr. Bereits zugestellte Clips werden nicht erneut gesendet, wenn du ihn wieder hinzufügst.",
  "Jellyfin FFmpeg": "Jellyfin FFmpeg",
  "Keep between 1 and 6 rendition tiers.":
    "Behalte zwischen 1 und 6 Qualitätsstufen bei.",
  "Leave blank to keep the current URL.":
    "Leer lassen, um die aktuelle URL zu behalten.",
  "Leave blank to keep the current secret.":
    "Leer lassen, um das aktuelle Secret zu behalten.",
  "Leave the query and fragment out of the URL.":
    "Lass Query und Fragment aus der URL weg.",
  "Leave the user name and password out of the URL.":
    "Lass Benutzername und Passwort aus der URL weg.",
  "Lets the recipient add a passkey and sign in. Replaces any earlier link.":
    "Lässt den Empfänger einen Passkey hinzufügen und sich anmelden. Ersetzt frühere Links.",
  "Limits apply before resizing (24 MP decode cap).":
    "Limits gelten vor dem Skalieren (24-MP-Dekodierungslimit).",
  "Link preview": "Link-Vorschau",
  "Loading quality...": "Qualität wird geladen...",
  Login: "Login",
  "Login backdrop": "Login-Hintergrund",
  "Login page preview": "Vorschau der Login-Seite",
  Logo: "Logo",
  "Manage usernames": "Nutzernamen verwalten",
  "Manual endpoints (only without discovery) and OIDC claim mappings.":
    "Manuelle Endpunkte (nur ohne Discovery) und OIDC-Claim-Zuordnungen.",
  "Max FPS": "Max. FPS",
  "Max FPS must be from 1 to 240.": "Max. FPS muss zwischen 1 und 240 liegen.",
  "Max bitrate": "Max. Bitrate",
  "Max bitrate must be from 100 to 100000 kbps.":
    "Die max. Bitrate muss zwischen 100 und 100000 kbps liegen.",
  "Maximum width × height, including rotated edits.":
    "Maximales Produkt aus Breite und Höhe, auch bei gedrehten Bearbeitungen.",
  Model: "Modell",
  "NVIDIA NVENC": "NVIDIA NVENC",
  "Never used": "Nie verwendet",
  "New webhook": "Neuer Webhook",
  "No active jobs": "Keine aktiven Aufgaben",
  "No sign-in method is available. Turn on passkeys, or configure single sign-on with the ALLOY_OIDC_* variables, then reload this page.":
    "Keine Anmeldemethode verfügbar. Schalte Passkeys ein oder richte Single Sign-on mit den ALLOY_OIDC_*-Variablen ein und lade die Seite dann neu.",
  "No users yet": "Noch keine Nutzer",
  "No webhooks yet": "Noch keine Webhooks",
  "No {label} artwork on SteamGridDB.":
    "Keine Bilder für {label} auf SteamGridDB.",
  "Only games without clips can be deleted.":
    "Nur Spiele ohne Clips können gelöscht werden.",
  "Open registrations": "Offene Registrierungen",
  "OpenID Connect. Leave fields empty to use the placeholder defaults.":
    "OpenID Connect. Leere Felder nutzen die Platzhalter-Standards.",
  PKCE: "PKCE",
  "Passkey link for {username}": "Passkey-Link für {username}",
  "Passkey sign-up only. Single sign-on has its own Create accounts setting.":
    "Nur für Passkey-Registrierungen. Single Sign-on hat eine eigene Einstellung „Konten erstellen“.",
  "Profile banner size (MiB)": "Profilbanner-Größe (MiB)",
  "Profile images & artwork": "Profilbilder & Grafiken",
  "Proof Key for Code Exchange.": "Proof Key for Code Exchange.",
  Provider: "Anbieter",
  "Provider account ID. Changing this breaks existing links.":
    "Konto-ID beim Anbieter. Eine Änderung trennt bestehende Verknüpfungen.",
  "Provider issuer or discovery document URL.":
    "Aussteller- oder Discovery-Dokument-URL des Anbieters.",
  "Public clips are announced here as soon as they finish encoding.":
    "Öffentliche Clips werden hier angekündigt, sobald ihre Kodierung fertig ist.",
  Quality: "Qualität",
  "Queuing announcement…": "Ankündigung wird eingereiht…",
  "Quota claim": "Kontingent-Claim",
  "Quota must be blank or a positive GiB value within the safe integer range.":
    "Das Kontingent muss leer oder ein positiver GiB-Wert im sicheren Ganzzahlbereich sein.",
  "Re-detect": "Neu erkennen",
  "Re-encode": "Neu codieren",
  "Re-encoding": "Wird neu codiert",
  Ready: "Bereit",
  Reannounce: "Erneut ankündigen",
  "Register this redirect URI with the provider.":
    "Registriere diese Redirect-URI beim Anbieter.",
  Registration: "Registrierung",
  "Registration, passkeys, browsing access, and single sign-on.":
    "Registrierung, Passkeys, Browsing-Zugriff und Single Sign-on.",
  "Release date": "Erscheinungsdatum",
  Released: "Veröffentlicht",
  Remove: "Entfernen",
  "Remove the saved secret": "Gespeichertes Secret entfernen",
  "Remove tier": "Stufe entfernen",
  Rendition: "Qualitätsstufe",
  "Rendition ladder": "Qualitätsstufen-Leiter",
  "Require sign-in to browse": "Anmeldung zum Browsen erforderlich",
  "Reserving slot…": "Slot wird reserviert…",
  Role: "Rolle",
  "Role claim": "Rollen-Claim",
  Scopes: "Scopes",
  "Screenshot resolution (megapixels)": "Screenshot-Auflösung (Megapixel)",
  "Screenshot size (MiB)": "Screenshot-Größe (MiB)",
  "Screenshot size and resolution, profile images, game artwork, storage quotas, and upload links.":
    "Screenshot-Größe und -Auflösung, Profilbilder, Spielgrafiken, Speicherkontingente und Upload-Links.",
  "Search games": "Spiele suchen",
  "Send test": "Test senden",
  "Sends clip frames to alloy-ml to suggest the game on upload.":
    "Schickt Clip-Frames an alloy-ml, um beim Upload das Spiel vorzuschlagen.",
  "Separate scopes with spaces.": "Trenne Scopes mit Leerzeichen.",
  "Set by ALLOY_OIDC_CLIENT_SECRET": "Durch ALLOY_OIDC_CLIENT_SECRET gesetzt",
  "Set by ALLOY_OIDC_ISSUER_URL. Unset it to use manual endpoints instead.":
    "Durch ALLOY_OIDC_ISSUER_URL gesetzt. Variable entfernen, um manuelle Endpunkte zu nutzen.",
  "Sets admin or user role on sign-in.":
    "Setzt die Rolle bei der Anmeldung auf admin oder user.",
  "Setup token": "Setup-Token",
  "Show the backdrop": "Hintergrund anzeigen",
  "Shown on the button as Continue with {name}.":
    "Steht auf der Schaltfläche als „Weiter mit {name}“.",
  "Sign in with {provider} as an account whose {claim} claim is admin. That account becomes the admin here.":
    "Melde dich mit {provider} mit einem Konto an, dessen Claim {claim} den Wert admin hat. Dieses Konto wird hier Admin.",
  "Sign-in stays off until the provider has a client secret.":
    "Die Anmeldung bleibt aus, bis der Anbieter ein Client-Secret hat.",
  "Signing secret": "Signatur-Secret",
  "Single sign-on": "Single Sign-on",
  "Single-use, expires in 1 hour. Won't be shown again.":
    "Einmal gültig, läuft nach 1 Stunde ab. Wird nicht erneut angezeigt.",
  "Single-use, expires in 7 days. Won't be shown again.":
    "Einmal gültig, läuft nach 7 Tagen ab. Wird nicht erneut angezeigt.",
  Slug: "Slug",
  "Software (CPU)": "Software (CPU)",
  "Source clips count toward your quota. Encoded copies do not.":
    "Quell-Clips zählen zu deinem Kontingent. Kodierte Kopien nicht.",
  "Starting quota for new accounts. Leave empty for unlimited.":
    "Startkontingent für neue Konten. Leer lassen für unbegrenzt.",
  "SteamGridDB artwork": "SteamGridDB-Bilder",
  "Stereo AAC bitrate for all renditions.":
    "Stereo-AAC-Bitrate für alle Qualitätsstufen.",
  Storage: "Speicher",
  "Storage & uploads": "Speicher & Uploads",
  "Storage quota (GiB)": "Speicherkontingent (GiB)",
  "Storage quota in GiB for new accounts.":
    "Speicherkontingent in GiB für neue Konten.",
  "Suggested accents": "Vorgeschlagene Akzente",
  "Sync usernames from the provider on sign-in and lock local edits.":
    "Übernimmt Nutzernamen beim Anmelden vom Anbieter und sperrt lokale Änderungen.",
  "Tag people": "Nutzer markieren",
  "Tagged in clip": "Im Clip getaggt",
  "Test delivered": "Test zugestellt",
  "The classifier that suggests the game of a new upload, and its model.":
    "Der Klassifikator, der das Spiel eines neuen Uploads vorschlägt, und sein Modell.",
  "The first account becomes the admin. Enter the setup token from the server log, or the value of ALLOY_SETUP_TOKEN if you set one.":
    "Das erste Konto wird Admin. Gib den Setup-Token aus dem Server-Log ein oder den Wert von ALLOY_SETUP_TOKEN, falls du einen gesetzt hast.",
  "The game and its artwork will be removed. This can't be undone.":
    "Das Spiel und seine Bilder werden gelöscht. Das kann nicht rückgängig gemacht werden.",
  "The selected {backend} encoder isn't available for {codec} on this server.":
    "Der ausgewählte {backend}-Encoder ist für {codec} auf diesem Server nicht verfügbar.",
  "The server's accent color and login backdrop.":
    "Akzentfarbe und Login-Hintergrund des Servers.",
  "The {backend} encoder for {codec} failed its test on this server. Pick another backend or check the GPU drivers.":
    "Der {backend}-Encoder für {codec} hat seinen Test auf diesem Server nicht bestanden. Wähle ein anderes Backend oder prüfe die GPU-Treiber.",
  "This ffmpeg build has no {backend} encoder for {codec}. Pick another backend or install jellyfin-ffmpeg.":
    "Dieser ffmpeg-Build hat keinen {backend}-Encoder für {codec}. Wähle ein anderes Backend oder installiere jellyfin-ffmpeg.",
  "This first account will be assigned the admin role.":
    "Diesem ersten Konto wird die Admin-Rolle zugewiesen.",
  "This game has no SteamGridDB artwork":
    "Dieses Spiel hat keine SteamGridDB-Bilder",
  "Tiers above the source resolution are skipped. Link preview is used for social embeds.":
    "Stufen oberhalb der Quellauflösung werden übersprungen. Die Link-Vorschau wird für Einbettungen genutzt.",
  "Tiers must differ in height, max FPS, or codec.":
    "Stufen müssen sich in Höhe, max. FPS oder Codec unterscheiden.",
  "Time before a clip upload link expires.":
    "Zeit, bis ein Clip-Upload-Link abläuft.",
  "Token URL": "Token-URL",
  "Token auth method": "Token-Auth-Methode",
  Top: "Top",
  Transcoding: "Transkodierung",
  "Transparent wordmark": "Transparente Wortmarke",
  "UID claim": "UID-Claim",
  Unban: "Entsperren",
  "Unban user": "Nutzer entsperren",
  "Unban {username}?": "{username} entsperren?",
  Unchanged: "Unverändert",
  Unlimited: "Unbegrenzt",
  Unreachable: "Nicht erreichbar",
  Unsaved: "Nicht gespeichert",
  "Update role and storage quota for {username}.":
    "Aktualisiere Rolle und Speicherkontingent für {username}.",
  "Upload limits": "Upload-Limits",
  "Upload link lifetime (minutes)": "Gültigkeit von Upload-Links (Minuten)",
  "Use an http or https URL.": "Verwende eine http- oder https-URL.",
  "Use at most {count} characters.": "Verwende höchstens {count} Zeichen.",
  "Use default ({model})": "Standard verwenden ({model})",
  "Use owner/name[@revision] or a local model name.":
    "Verwende owner/name[@revision] oder einen lokalen Modellnamen.",
  "Use the secret from the environment": "Secret aus der Umgebung verwenden",
  "Use this {label} artwork": "Dieses Bild für {label} verwenden",
  "Used to sign each payload so your endpoint can verify it.":
    "Wird verwendet, um jede Nutzlast zu signieren, damit dein Endpunkt sie verifizieren kann.",
  "User info URL": "Userinfo-URL",
  "Username claim": "Nutzername-Claim",
  "Username for new accounts, and synced on sign-in when managed.":
    "Nutzername für neue Konten; wird bei Verwaltung bei jeder Anmeldung übernommen.",
  "VA-API": "VA-API",
  "VA-API device": "VA-API-Gerät",
  "Verify that you run this server":
    "Bestätige, dass du diesen Server betreibst",
  "Video codec": "Videocodec",
  "Video codec, hardware acceleration, quality, audio, and the rendition ladder for new uploads.":
    "Videocodec, Hardware-Beschleunigung, Qualität, Audio und die Qualitätsstufen-Leiter für neue Uploads.",
  "View on Hugging Face": "Auf Hugging Face ansehen",
  Webhooks: "Webhooks",
  "Your endpoint receives a signed JSON payload.":
    "Dein Endpunkt erhält eine signierte JSON-Nutzlast.",
  "e.g. #clips": "z. B. #clips",
  "ffmpeg not detected": "ffmpeg nicht erkannt",
  fps: "fps",
  kbps: "kbps",
  "{codec} isn't available with {backend} on this server.":
    "{codec} ist auf diesem Server nicht mit {backend} verfügbar.",
  "{kbps} kbps": "{kbps} kbps",
  "{model} · {games}": "{model} · {games}",
  "{model} · {games} · trained {date}":
    "{model} · {games} · trainiert am {date}",
  "{provider} renders the clip link as a playable preview.":
    "{provider} zeigt den Clip-Link als abspielbare Vorschau an.",
  "{provider} still creates accounts on first sign-in. Disable Create accounts below to stop it.":
    "{provider} erstellt beim ersten Anmelden weiterhin Konten. Schalte „Konten erstellen“ unten aus, um das zu stoppen.",
} satisfies TranslationCatalog
