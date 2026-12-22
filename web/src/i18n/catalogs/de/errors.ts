import type { TranslationCatalog } from "../catalog"

export const ERRORS_MESSAGES = {
  "A newer upload replaced this clip; delete the failed one":
    "Ein neuerer Upload hat diesen Clip ersetzt. Lösche den fehlgeschlagenen Clip.",
  "Account deletion is in progress": "Das Konto wird gerade gelöscht",
  "Account not found.": "Konto nicht gefunden.",
  "Account recovery failed": "Kontowiederherstellung fehlgeschlagen",
  "Account state changed during sign-in. Try again.":
    "Kontostatus während der Anmeldung geändert. Versuche es erneut.",
  "Animated images are not supported":
    "Animierte Bilder werden nicht unterstützt",
  "Clip is already being finalized": "Der Clip wird bereits abgeschlossen",
  "Clip is already processing": "Der Clip wird bereits verarbeitet",
  "Clip is missing source media": "Dem Clip fehlt die Quelldatei",
  "Copy error": "Fehler kopieren",
  "Could not allocate a unique username":
    "Ein eindeutiger Nutzername konnte nicht vergeben werden",
  "Could not create a recovery key":
    "Wiederherstellungsschlüssel konnte nicht erstellt werden",
  "Could not create user.": "Nutzer konnte nicht erstellt werden.",
  "Could not determine media duration":
    "Die Dauer der Datei konnte nicht ermittelt werden",
  "Could not link OAuth account.": "OAuth-Konto konnte nicht verknüpft werden.",
  "Could not load the recovery key":
    "Wiederherstellungsschlüssel konnte nicht geladen werden",
  "Could not prepare clip.": "Clip konnte nicht vorbereitet werden.",
  "Could not read video metadata":
    "Videometadaten konnten nicht gelesen werden",
  "Could not start upload.": "Upload konnte nicht gestartet werden.",
  "Couldn't copy error details": "Fehlerdetails konnten nicht kopiert werden",
  "Empty image data": "Die Bilddatei ist leer",
  "Enter the setup token first.": "Gib zuerst den Setup-Token ein.",
  "Failed to fetch": "Server nicht erreichbar. Versuche es erneut.",
  "Image content type did not match bytes":
    "Der Bildtyp passt nicht zum Inhalt der Datei",
  "Internal Server Error": "Interner Serverfehler",
  "Invalid image dimensions": "Ungültige Bildabmessungen",
  "Media processing cancelled for clip mutation":
    "Die Verarbeitung wurde wegen einer Änderung am Clip abgebrochen",
  "Media processing failed": "Die Verarbeitung ist fehlgeschlagen",
  "Media processing gave up after {count} attempts; the last one stopped without finishing":
    "Die Verarbeitung wurde nach {count} Versuchen aufgegeben, der letzte brach ohne Ergebnis ab",
  "Media processing interrupted by shutdown":
    "Die Verarbeitung wurde durch einen Neustart des Servers unterbrochen",
  "Missing OAuth state.": "OAuth-Status fehlt.",
  "Missing video dimensions": "Dem Video fehlen Angaben zur Auflösung",
  "Network error during upload": "Netzwerkfehler beim Hochladen",
  "NetworkError when attempting to fetch resource.":
    "Der Server ist nicht erreichbar. Bitte versuche es erneut.",
  "No Funkbild account is linked to this OAuth account. Sign in with another method and link it from settings.":
    "Mit diesem OAuth-Konto ist kein Funkbild-Konto verknüpft. Melde dich mit einer anderen Methode an und verknüpfe es in den Einstellungen.",
  "No video track found": "Keine Videospur gefunden",
  "OAuth account is already linked to another user.":
    "Das OAuth-Konto ist bereits mit einem anderen Nutzer verknüpft.",
  "OAuth callback URL is not trusted.":
    "Die OAuth-Rückruf-URL ist nicht vertrauenswürdig.",
  "OAuth profile is missing a subject.":
    "Im OAuth-Profil fehlt eine Nutzerkennung.",
  "OAuth provider endpoints are incomplete.":
    "Die Endpunkte des OAuth-Anbieters sind unvollständig.",
  "OAuth provider is not enabled.": "Der OAuth-Anbieter ist nicht aktiviert.",
  "OAuth sign-in did not start in this browser.":
    "Die OAuth-Anmeldung wurde nicht in diesem Browser gestartet.",
  "OAuth sign-in expired. Try again.":
    "OAuth-Anmeldung abgelaufen. Versuche es erneut.",
  "OAuth sign-in failed": "OAuth-Anmeldung fehlgeschlagen",
  "OAuth sign-in failed.": "OAuth-Anmeldung fehlgeschlagen.",
  "OAuth state payload is invalid.": "Die OAuth-Statusdaten sind ungültig.",
  "Only an account your sign-in provider marks as an admin can finish setup.":
    "Nur ein Konto, das dein Anmeldeanbieter als Admin kennzeichnet, kann die Einrichtung abschließen.",
  "Page not found": "Seite nicht gefunden",
  "Passkey challenge payload is invalid.":
    "Die Daten der Passkey-Anfrage sind ungültig.",
  "Passkey is not registered.": "Dieser Passkey ist nicht registriert.",
  "Passkey registration expired. Try again.":
    "Passkey-Registrierung abgelaufen. Versuche es erneut.",
  "Passkey registration failed.": "Passkey-Registrierung fehlgeschlagen.",
  "Passkey registration payload is invalid.":
    "Die Passkey-Registrierungsdaten sind ungültig.",
  "Passkey sign-in expired. Try again.":
    "Passkey-Anmeldung abgelaufen. Versuche es erneut.",
  "Passkey sign-in failed": "Passkey-Anmeldung fehlgeschlagen",
  "Passkey sign-in failed.": "Passkey-Anmeldung fehlgeschlagen.",
  "Passkey sign-in is currently disabled.":
    "Passkey-Anmeldung ist derzeit deaktiviert.",
  "Passkey sign-in is enabled, but this browser does not support passkeys.":
    "Passkey-Anmeldung ist aktiviert, aber dieser Browser unterstützt keine Passkeys.",
  "Passkey sign-up is currently disabled.":
    "Passkey-Registrierung ist derzeit deaktiviert.",
  "Passkey sign-up is enabled, but this browser does not support passkeys.":
    "Passkey-Registrierung ist aktiviert, aber dieser Browser unterstützt keine Passkeys.",
  "Processed screenshot exceeds storage quota":
    "Der verarbeitete Screenshot überschreitet dein Speicherkontingent",
  "Processed screenshot exceeds {limit}":
    "Der verarbeitete Screenshot ist größer als {limit}",
  "Recording is missing source content type": "Der Aufnahme fehlt der Dateityp",
  "Session not found.": "Sitzung nicht gefunden.",
  "Setup is already complete.": "Die Einrichtung ist bereits abgeschlossen.",
  "Sign out to end the current session.":
    "Melde dich ab, um die aktuelle Sitzung zu beenden.",
  "Something went wrong": "Etwas ist schiefgelaufen",
  "Storage quota exceeded": "Speicherkontingent überschritten",
  "That setup token is not valid.": "Dieser Setup-Token ist nicht gültig.",
  "That username and recovery key do not match.":
    "Nutzername und Wiederherstellungsschlüssel passen nicht zusammen.",
  "The clip's upload is gone; upload it again":
    "Die hochgeladene Datei ist nicht mehr da. Lade sie noch einmal hoch.",
  "The page may have moved, been deleted, or never existed.":
    "Die Seite wurde vielleicht verschoben, gelöscht oder hat nie existiert.",
  "The server is out of storage space":
    "Auf dem Server ist kein Speicherplatz mehr frei",
  "The trim range lies outside the media duration":
    "Der Zuschnitt liegt außerhalb der Videolänge",
  "The uploaded file is not an MP4 video":
    "Die hochgeladene Datei ist kein MP4-Video",
  "This link has expired or was already used.":
    "Dieser Link ist abgelaufen oder wurde schon benutzt.",
  "This view failed to load.": "Diese Ansicht konnte nicht geladen werden.",
  "Timed out while reading video metadata":
    "Zeitüberschreitung beim Lesen der Videometadaten",
  "Thumbnail extraction failed transiently":
    "Das Vorschaubild konnte nicht erzeugt werden",
  "Too many requests": "Zu viele Anfragen",
  "Trimmed clip is missing its committed cut":
    "Dem zugeschnittenen Clip fehlt die fertige Schnittfassung",
  "Unknown game": "Unbekanntes Spiel",
  "Unsupported or invalid image data":
    "Das Bild ist beschädigt oder hat ein nicht unterstütztes Format",
  "Upload bytes are missing": "Die hochgeladenen Daten fehlen auf dem Server",
  "Upload content type did not match declared type":
    "Der Dateityp weicht von der Angabe beim Start des Uploads ab",
  "Upload could not be completed":
    "Der Upload konnte nicht abgeschlossen werden",
  "Upload is already being initiated": "Der Upload wird bereits gestartet",
  "Upload part did not match declared size":
    "Ein Teil des Uploads kam unvollständig an",
  "Upload size did not match declared size":
    "Die Dateigröße weicht von der Angabe beim Start des Uploads ab",
  "Upload ticket expired": "Das Zeitfenster für den Upload ist abgelaufen",
  "Upload ticket has expired or already been used":
    "Das Zeitfenster für den Upload ist abgelaufen oder der Upload ist schon abgeschlossen",
  "Upload ticket missing": "Der Server kennt diesen Upload nicht mehr",
  "Upload timed out": "Zeitüberschreitung beim Hochladen",
  "Upload was interrupted": "Der Upload wurde unterbrochen",
  "Uploaded screenshot is missing":
    "Der hochgeladene Screenshot fehlt auf dem Server",
  "Uploaded source is missing": "Die hochgeladene Datei fehlt auf dem Server",
  "{fallback}: {message}": "{fallback}: {message}",
} satisfies TranslationCatalog
