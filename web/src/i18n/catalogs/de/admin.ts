import type { TranslationCatalog } from "../catalog"

export const ADMIN_MESSAGES = {
  "A group that manages users or the instance can't be a default.":
    "Eine Gruppe, die Nutzer oder die Instanz verwaltet, kann kein Standard sein.",
  "Add hashtag": "Hashtag hinzufügen",
  "Add tier": "Stufe hinzufügen",
  "Add webhook": "Webhook hinzufügen",
  Admin: "Admin",
  Administration: "Administration",
  Advanced: "Erweitert",
  "funkbild-ml {version}": "funkbild-ml {version}",
  "Also read claims from the user info endpoint.":
    "Liest Claims auch vom User-Info-Endpunkt.",
  "Changes apply to {count} member right away.":
    "Änderungen gelten sofort für {count} Mitglied.",
  "Changes apply to {count} members right away.":
    "Änderungen gelten sofort für {count} Mitglieder.",
  "Couldn't delete permission group":
    "Berechtigungsgruppe konnte nicht gelöscht werden",
  "Couldn't save permission group":
    "Berechtigungsgruppe konnte nicht gespeichert werden",
  "Create group": "Gruppe erstellen",
  "Create permission group": "Berechtigungsgruppe erstellen",
  "Current effective quota: {quota}.":
    "Aktuelles wirksames Kontingent: {quota}.",
  "Custom limit": "Eigenes Limit",
  Default: "Standard",
  "Default for new users": "Standard für neue Nutzer",
  "Define permissions, quotas, and OIDC claim mappings.":
    "Berechtigungen, Kontingente und OIDC-Claim-Zuordnungen.",
  "Delete group": "Gruppe löschen",
  "Delete {name}?": "{name} löschen?",
  "e.g. game-curators": "z. B. game-curators",
  "Edit group": "Gruppe bearbeiten",
  "Edit permission group": "Berechtigungsgruppe bearbeiten",
  "Enter a positive GiB value within the safe integer range.":
    "Gib einen positiven GiB-Wert im zulässigen Ganzzahlbereich ein.",
  "Failed to load permission groups":
    "Berechtigungsgruppen konnten nicht geladen werden",
  "Fallback quota when neither a user override nor their groups set one. Leave empty for unlimited.":
    "Ausweichkontingent, wenn weder der Nutzer noch seine Gruppen eines festlegen. Leer lassen für unbegrenzt.",
  "Fallback storage quota and lifetime for future upload links.":
    "Ausweichkontingent und Gültigkeitsdauer für künftige Upload-Links.",
  GiB: "GiB",
  "Grants permissions you don't hold.":
    "Erteilt Berechtigungen, die du nicht besitzt.",
  "Group actions": "Gruppenaktionen",
  Groups: "Gruppen",
  "Groups claim": "Gruppen-Claim",
  "Inherit default": "Standard erben",
  "Inherit from groups": "Von Gruppen erben",
  "Lowercase letters, digits, dashes and underscores. It can't be changed later.":
    "Kleinbuchstaben, Ziffern, Binde- und Unterstriche. Er lässt sich später nicht ändern.",
  "Manage groups": "Gruppen verwalten",
  "Manage quotas": "Kontingente verwalten",
  "Manage permission groups, storage quotas, and account access.":
    "Gruppen, Speicherkontingente und Kontozugriff.",
  "Matches permission group slugs or OIDC claim values on sign-in.":
    "Gleicht bei der Anmeldung Gruppen-Slugs oder OIDC-Claim-Werte ab.",
  member: "Mitglied",
  members: "Mitglieder",
  "Members hold every permission checked here.":
    "Mitglieder besitzen jede hier ausgewählte Berechtigung.",
  "Members will lose any permissions granted only by this group.":
    "Mitglieder verlieren Berechtigungen, die nur diese Gruppe erteilt.",
  "New accounts join every default group.":
    "Neue Konten treten jeder Standardgruppe bei.",
  "No permissions": "Keine Berechtigungen",
  "OIDC: {claim}": "OIDC: {claim}",
  'Per-user storage quota override in GiB, or "unlimited".':
    "Nutzerbezogene Überschreibung des Speicherkontingents in GiB oder „unlimited“.",
  "permission group": "Berechtigungsgruppe",
  "Permission groups": "Berechtigungsgruppen",
  "permission groups": "Berechtigungsgruppen",
  Permissions: "Berechtigungen",
  "Quota: {quota}": "Kontingent: {quota}",
  "Send new clips to Discord, Fluxer, or another service.":
    "Neue Clips an Discord, Fluxer oder andere Dienste senden.",
  "Announces public clips once per webhook. Authors can opt out.":
    "Kündigt öffentliche Clips einmal pro Webhook an. Autoren können das abwählen.",
  "Apple VideoToolbox": "Apple VideoToolbox",
  "Applies to new uploads, edits, and queued screenshots.":
    "Gilt für neue Uploads, Bearbeitungen und wartende Screenshots.",
  Audio: "Audio",
  "Audio bitrate": "Audio-Bitrate",
  Authentication: "Authentifizierung",
  "Authorization URL": "Autorisierungs-URL",
  "Avatar URL imported if none is set.":
    "Avatar-URL, falls noch kein Avatar gesetzt ist.",
  "Avatar claim": "Avatar-Claim",
  "Avatar size (MiB)": "Avatar-Größe (MiB)",
  Ban: "Sperren",
  "Ban user": "Nutzer sperren",
  "Ban {username}?": "{username} sperren?",
  Banned: "Gesperrt",
  Bitrate: "Bitrate",
  "Bitrate must be from 100 to 100000 kbps.":
    "Die Bitrate muss zwischen 100 und 100000 kbps liegen.",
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
    "Befördere zuerst einen anderen Admin und stuf dich dann auf der Profilseite herab.",
  Detected: "Erkannt",
  "Detecting...": "Wird erkannt …",
  "Disable Link": "Link deaktivieren",
  Discord: "Discord",
  "Display name": "Anzeigename",
  "Downloading {model}…": "{model} wird heruntergeladen…",
  "Edit game": "Spiel bearbeiten",
  "Edit user": "Nutzer bearbeiten",
  "Manage roles, storage quotas, and account access.":
    "Verwalte Rollen, Speicherkontingente und Kontozugriff.",
  "Edit webhook": "Webhook bearbeiten",
  "Enable {name}": "{name} aktivieren",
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
  "Existing clips update in the background. Only new or changed tiers are encoded.":
    "Vorhandene Clips werden im Hintergrund angepasst. Nur neue oder geänderte Stufen werden codiert.",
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
  "Manual endpoints for OpenID Connect providers without discovery, and claim mappings.":
    "Manuelle Endpunkte für OpenID-Connect-Anbieter ohne Discovery und Claim-Zuordnungen.",
  "Max FPS": "Max. FPS",
  "Max FPS must be from 1 to 240.": "Max. FPS muss zwischen 1 und 240 liegen.",
  "Maximum width × height, including rotated edits.":
    "Maximal Breite × Höhe, auch nach dem Drehen.",
  Model: "Modell",
  "NVIDIA NVENC": "NVIDIA NVENC",
  "Never used": "Nie verwendet",
  "New webhook": "Neuer Webhook",
  "No active jobs": "Keine aktiven Aufgaben",
  "No sign-in method is available. Turn on passkeys, or configure single sign-on with the FUNKBILD_OIDC_* variables, then reload this page.":
    "Keine Anmeldemethode verfügbar. Schalte Passkeys ein oder richte Single Sign-on mit den FUNKBILD_OIDC_*-Variablen ein und lade die Seite dann neu.",
  "No users yet": "Noch keine Nutzer",
  "No webhooks yet": "Noch keine Webhooks",
  "No {label} artwork on SteamGridDB.":
    "Keine Bilder für {label} auf SteamGridDB.",
  "Not loaded": "Nicht geladen",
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
  "Provider issuer or discovery document URL. Changing the issuer breaks existing links.":
    "Aussteller- oder Discovery-Dokument-URL des Anbieters. Ein anderer Aussteller trennt bestehende Verknüpfungen.",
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
  "Control who can register, sign in, and browse clips.":
    "Wer sich registrieren, anmelden und Clips ansehen darf.",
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
  "Saving applies the new default at once to every account without its own or a group quota. Accounts over it can't start uploads, and their uploads in progress can fail.":
    "Beim Speichern gilt das neue Standardkontingent sofort für alle Konten ohne eigenes oder Gruppenkontingent. Wer darüber liegt, kann keine Uploads mehr starten, und laufende Uploads können fehlschlagen.",
  Scopes: "Scopes",
  "Screenshot resolution (megapixels)": "Screenshot-Auflösung (Megapixel)",
  "Screenshot size (MiB)": "Screenshot-Größe (MiB)",
  "Set image limits, storage quotas, and upload link lifetimes.":
    "Bildgrößen, Kontingente und Gültigkeit von Upload-Links.",
  "Search games": "Spiele suchen",
  "Send test": "Test senden",
  "Sends clip frames to funkbild-ml to suggest the game on upload.":
    "Schickt Clip-Frames an funkbild-ml, um beim Upload das Spiel vorzuschlagen.",
  "Separate scopes with spaces. openid is required.":
    "Trenne Scopes mit Leerzeichen. openid ist erforderlich.",
  "Set by FUNKBILD_OIDC_CLIENT_SECRET":
    "Durch FUNKBILD_OIDC_CLIENT_SECRET gesetzt",
  "Set by FUNKBILD_OIDC_ISSUER_URL. Unset it to use manual endpoints instead.":
    "Durch FUNKBILD_OIDC_ISSUER_URL gesetzt. Variable entfernen, um manuelle Endpunkte zu nutzen.",
  "Set linked users' permission groups from the groups claim on every sign-in. A claim that names no group leaves them in the default groups.":
    "Setzt die Berechtigungsgruppen verknüpfter Nutzer bei jeder Anmeldung aus dem Gruppen-Claim. Nennt der Claim keine Gruppe, bleiben sie in den Standardgruppen.",
  "Sets admin or user role on sign-in.":
    "Setzt die Rolle bei der Anmeldung auf admin oder user.",
  "Setup token": "Setup-Token",
  "Show public clips": "Öffentliche Clips anzeigen",
  "A moving wall of public clips replaces the dots.":
    "Eine bewegte Wand aus öffentlichen Clips ersetzt die Punkte.",
  "Shown on the button as Continue with {name}.":
    "Steht auf der Schaltfläche als „Weiter mit {name}“.",
  "Sign in with {provider} as an account whose {claim} claim is admin. That account becomes the admin here.":
    "Melde dich mit {provider} mit einem Konto an, dessen Claim {claim} den Wert admin hat. Dieses Konto wird hier Admin.",
  "Sign-in stays off until the provider has a client secret.":
    "Die Anmeldung bleibt aus, bis der Anbieter ein Client-Secret hat.",
  "Signing secret": "Signatur-Secret",
  "Single sign-on": "Single Sign-on",
  "Single sign-on group": "Single-Sign-on-Gruppe",
  "Single sign-on sets this user's groups each time they sign in, so a change here lasts until their next sign-in.":
    "Single Sign-on setzt die Gruppen dieses Nutzers bei jeder Anmeldung neu. Änderungen hier gelten bis zur nächsten Anmeldung.",
  "Single sign-on sets this user's storage quota override each time they sign in, so a change here lasts until their next sign-in.":
    "Single Sign-on setzt das Kontingent dieses Nutzers bei jeder Anmeldung neu. Änderungen hier gelten bis zur nächsten Anmeldung.",
  "Single-use, expires in 1 hour. Won't be shown again.":
    "Einmal gültig, läuft nach 1 Stunde ab. Wird nicht erneut angezeigt.",
  "Single-use, expires in 7 days. Won't be shown again.":
    "Einmal gültig, läuft nach 7 Tagen ab. Wird nicht erneut angezeigt.",
  Slug: "Slug",
  "Software (CPU)": "Software (CPU)",
  "Source clips count toward your quota. Encoded copies do not.":
    "Quell-Clips zählen zu deinem Kontingent. Kodierte Kopien nicht.",
  "SteamGridDB artwork": "SteamGridDB-Bilder",
  "Stereo AAC bitrate for all renditions.":
    "Stereo-AAC-Bitrate für alle Qualitätsstufen.",
  Storage: "Speicher",
  "Storage & uploads": "Speicher & Uploads",
  "Storage quota": "Speicherkontingent",
  "Storage quota (GiB)": "Speicherkontingent (GiB)",
  "Storage quota override": "Individuelles Speicherkontingent",
  "Sync linked users' per-user storage quota override from the quota claim on every sign-in. Omitting the claim falls back to their permission groups.":
    "Übernimmt bei jeder Anmeldung die Speicherkontingent-Überschreibung aus dem Kontingent-Claim. Ohne Claim gelten die Berechtigungsgruppen.",
  "Sync usernames from the provider on sign-in and lock local edits.":
    "Übernimmt Nutzernamen beim Anmelden vom Anbieter und sperrt lokale Änderungen.",
  "When a user belongs to multiple groups, the most generous quota applies.":
    "Gehört ein Nutzer mehreren Gruppen an, gilt das großzügigste Kontingent.",
  "Tag people": "Nutzer markieren",
  "Tagged in clip": "Im Clip getaggt",
  "Test delivered": "Test zugestellt",
  "Choose the classifier and model used to identify games in clips.":
    "Klassifikator und Modell für die Spielerkennung.",
  "The Admin group always keeps this permission.":
    "Die Admin-Gruppe behält diese Berechtigung immer.",
  "The first account becomes the admin. Enter the setup token from the server log, or the value of FUNKBILD_SETUP_TOKEN if you set one.":
    "Das erste Konto wird Admin. Gib den Setup-Token aus dem Server-Log ein oder den Wert von FUNKBILD_SETUP_TOKEN, falls du einen gesetzt hast.",
  "The game and its artwork will be removed. This can't be undone.":
    "Das Spiel und seine Bilder werden gelöscht. Das kann nicht rückgängig gemacht werden.",
  "The selected {backend} encoder isn't available for {codec} on this server.":
    "Der ausgewählte {backend}-Encoder ist für {codec} auf diesem Server nicht verfügbar.",
  "Customize the sign-in page backdrop.":
    "Hintergrund der Anmeldeseite anpassen.",
  "The value in the provider's groups claim that puts someone in this group. Leave empty to match the slug.":
    "Der Wert im Gruppen-Claim des Anbieters, der jemanden dieser Gruppe zuordnet. Leer lassen, um den Slug zu verwenden.",
  "The {backend} encoder for {codec} failed its test on this server. Pick another backend or check the GPU drivers.":
    "Der {backend}-Encoder für {codec} hat seinen Test auf diesem Server nicht bestanden. Wähle ein anderes Backend oder prüfe die GPU-Treiber.",
  "This ffmpeg build has no {backend} encoder for {codec}. Pick another backend or install jellyfin-ffmpeg.":
    "Dieser ffmpeg-Build hat keinen {backend}-Encoder für {codec}. Wähle ein anderes Backend oder installiere jellyfin-ffmpeg.",
  "This first account will be assigned the admin role.":
    "Diesem ersten Konto wird die Admin-Rolle zugewiesen.",
  "This game has no SteamGridDB artwork":
    "Dieses Spiel hat keine SteamGridDB-Bilder",
  "Every tier includes SDR. Enable HDR to add a 10-bit version for HDR clips. AV1 tiers use AV1 for HDR. Other tiers use HEVC.":
    "Jede Stufe enthält SDR. Aktiviere HDR für eine zusätzliche 10-Bit-Version bei HDR-Clips. AV1-Stufen nutzen dafür AV1, alle anderen HEVC.",
  "HDR for {tier}": "HDR für {tier}",
  "This group grants permissions you don't hold, so you can't change it.":
    "Diese Gruppe erteilt Berechtigungen, die dir fehlen. Du kannst sie nicht ändern.",
  "This removes your own access to user management. You won't be able to undo it yourself.":
    "Damit entziehst du dir selbst den Zugriff auf die Nutzerverwaltung. Du kannst das nicht selbst rückgängig machen.",
  "This user holds permissions you don't, so you can't manage them.":
    "Dieser Nutzer hat Berechtigungen, die dir fehlen. Du kannst ihn nicht verwalten.",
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
  "Update permission groups and storage quota for {username}.":
    "Berechtigungsgruppen und Speicherkontingent für {username} aktualisieren.",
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
    "Signiert jede Nutzlast, damit dein Endpunkt sie prüfen kann.",
  "User info URL": "Userinfo-URL",
  "Username claim": "Nutzername-Claim",
  "Username for new accounts, and synced on sign-in when managed.":
    "Nutzername für neue Konten; wird bei Verwaltung bei jeder Anmeldung übernommen.",
  "VA-API": "VA-API",
  "VA-API device": "VA-API-Gerät",
  "Verify that you run this server":
    "Bestätige, dass du diesen Server betreibst",
  "Video codec": "Videocodec",
  "Choose how Funkbild encodes video and audio for playback.":
    "Wie Funkbild Video und Audio für die Wiedergabe kodiert.",
  "View on Hugging Face": "Auf Hugging Face ansehen",
  Webhooks: "Webhooks",
  "You can view these settings, but changing single sign-on also needs the Manage users permission.":
    "Du kannst diese Einstellungen ansehen, aber für Änderungen an Single Sign-on ist zusätzlich die Berechtigung „Nutzer verwalten“ nötig.",
  "You can't grant a permission you don't hold.":
    "Du kannst keine Berechtigung erteilen, die du nicht besitzt.",
  "Your endpoint receives a signed JSON payload.":
    "Dein Endpunkt erhält eine signierte JSON-Nutzlast.",
  "e.g. #clips": "z. B. #clips",
  "ffmpeg not detected": "ffmpeg nicht erkannt",
  fps: "fps",
  kbps: "kbps",
  "{codec} isn't available with {backend} on this server.":
    "{codec} ist auf diesem Server nicht mit {backend} verfügbar.",
  "{details}. On disk, not in memory. It loads when the next upload needs it.":
    "{details}. Auf der Festplatte, nicht im Speicher. Es wird geladen, sobald der nächste Upload es braucht.",
  "{kbps} kbps": "{kbps} kbps",
  "{model} · {games}": "{model} · {games}",
  "{model} · {games} · trained {date}":
    "{model} · {games} · trainiert am {date}",
  "{provider} renders the clip link as a playable preview.":
    "{provider} zeigt den Clip-Link als abspielbare Vorschau an.",
  "{provider} still creates accounts on first sign-in. Disable Create accounts below to stop it.":
    "{provider} erstellt beim ersten Anmelden weiterhin Konten. Schalte „Konten erstellen“ unten aus, um das zu stoppen.",
} satisfies TranslationCatalog
