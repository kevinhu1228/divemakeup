package ui

// v091I18nDict centralizes all v0.9.1 user-visible strings across all 8 supported concrete
// languages (zh, zh-TW, en, ja, de, ko, es, fr).
var v091I18nDict = map[string]locale8{
	// Issue #30: SelfCheck all-black frame detection.
	"selfcheck_capture_black_frame": {
		zh: "截屏返回全黑画面 — 可尝试设置 DIVE_WIN_CAPTURE_BACKEND=gdi 或检查屏幕录制权限",
		tw: "擷取返回全黑畫面 — 可嘗試設定 DIVE_WIN_CAPTURE_BACKEND=gdi 或檢查螢幕錄製權限",
		en: "Capture returned an all-black frame — try DIVE_WIN_CAPTURE_BACKEND=gdi or check Screen Recording permission",
		ja: "画面キャプチャが真っ黒です — DIVE_WIN_CAPTURE_BACKEND=gdi を試すか、画面収録の権限を確認してください",
		de: "Aufnahme lieferte ein schwarzes Bild — DIVE_WIN_CAPTURE_BACKEND=gdi testen oder Bildschirmaufnahme-Rechte prüfen",
		ko: "화면 캡처가 검은 화면을 반환했습니다 — DIVE_WIN_CAPTURE_BACKEND=gdi 설정을 시도하거나 화면 기록 권한을 확인하세요",
		es: "La captura devolvió una imagen negra — prueba DIVE_WIN_CAPTURE_BACKEND=gdi o revisa el permiso de grabación de pantalla",
		fr: "La capture a renvoyé une image noire — essayez DIVE_WIN_CAPTURE_BACKEND=gdi ou vérifiez l'autorisation d'enregistrement",
	},

	// Issue #29: Allow LAN Plaintext HTTP toggle & validation hints.
	"allow_lan_http_title": {
		zh: "允许局域网 HTTP（无 TLS）",
		tw: "允許區域網路 HTTP（無 TLS）",
		en: "Allow LAN HTTP (no TLS)",
		ja: "LAN HTTP を許可（TLS なし）",
		de: "LAN-HTTP erlauben (ohne TLS)",
		ko: "LAN HTTP 허용 (TLS 없음)",
		es: "Permitir HTTP en LAN (sin TLS)",
		fr: "Autoriser HTTP LAN (sans TLS)",
	},
	"allow_lan_http_desc": {
		zh: "允许带明确端口的私有局域网 IP（如 http://192.168.1.10:11434）；仍需 AI 数据共享授权，且禁止公网 HTTP。",
		tw: "允許帶明確連接埠的私有區域網路 IP（如 http://192.168.1.10:11434）；仍需 AI 資料共享授權，且禁止公網 HTTP。",
		en: "Allows private RFC1918 LAN IPs with explicit port (e.g. http://192.168.1.10:11434); AI data-sharing consent is still required and public HTTP stays blocked.",
		ja: "明示ポート付きのプライベート LAN IP（例: http://192.168.1.10:11434）を許可します。AI データ共有同意は必要で、公開 HTTP は引き続き拒否されます。",
		de: "Erlaubt private LAN-IPs (RFC1918) mit explizitem Port (z. B. http://192.168.1.10:11434); KI-Freigabe bleibt erforderlich, öffentliches HTTP bleibt gesperrt.",
		ko: "포트가 명시된 사설 LAN IP(예: http://192.168.1.10:11434)를 허용합니다. AI 데이터 공유 동의는 여전히 필요하며 공용 HTTP는 계속 차단됩니다.",
		es: "Permite IPs privadas LAN (RFC1918) con puerto explícito (ej. http://192.168.1.10:11434); sigue requiriendo consentimiento de IA y bloquea HTTP público.",
		fr: "Autorise les IP privées LAN (RFC1918) avec port explicite (ex. http://192.168.1.10:11434) ; le consentement IA reste requis et le HTTP public reste bloqué.",
	},
	"err_plain_http_lan_hint": {
		zh: "远程接口必须使用 https://；如需连接局域网服务，请先在「安全与权限」中开启「允许局域网 HTTP（无 TLS）」。",
		tw: "遠端介面必須使用 https://；如需連接區域網路服務，請先在「安全與權限」中開啟「允許區域網路 HTTP（無 TLS）」。",
		en: "Remote endpoints must use https://. For private LAN IPs, enable \"Allow LAN HTTP (no TLS)\" under Safety & Permissions.",
		ja: "リモート接続には https:// が必要です。LAN 内サーバーには「安全と権限」で「LAN HTTP を許可（TLS なし）」を有効にしてください。",
		de: "Remote-Endpunkte müssen https:// nutzen. Für private LAN-IPs aktivieren Sie „LAN-HTTP erlauben (ohne TLS)“ unter Sicherheit & Rechte.",
		ko: "원격 주소는 https://를 사용해야 합니다. 사설 LAN IP를 쓰려면 ‘안전 및 권한’에서 ‘LAN HTTP 허용 (TLS 없음)’을 켜세요.",
		es: "Los destinos remotos deben usar https://. Para IPs privadas LAN, activa «Permitir HTTP en LAN (sin TLS)» en Seguridad y permisos.",
		fr: "Les points distants exigent https://. Pour une IP privée LAN, activez « Autoriser HTTP LAN (sans TLS) » dans Sécurité et permissions.",
	},
	"err_lan_http_format": {
		zh: "局域网 HTTP 仅支持本机或带明确端口的私有网段 IP（如 http://192.168.x.x:11434）。",
		tw: "區域網路 HTTP 僅支援本機或帶明確連接埠的私有網段 IP（如 http://192.168.x.x:11434）。",
		en: "LAN HTTP only accepts loopback or numeric RFC1918/IPv6-ULA private IPs with an explicit port (e.g. http://192.168.x.x:11434).",
		ja: "LAN HTTP はループバックまたは明示ポート付きのプライベート IP（例: http://192.168.x.x:11434）のみ利用できます。",
		de: "LAN-HTTP akzeptiert nur Loopback oder numerische RFC1918/IPv6-ULA-IPs mit explizitem Port (z. B. http://192.168.x.x:11434).",
		ko: "LAN HTTP는 루프백 또는 포트가 명시된 사설 RFC1918/IPv6-ULA IP(예: http://192.168.x.x:11434)만 허용합니다.",
		es: "HTTP en LAN solo admite loopback o IPs privadas RFC1918/IPv6-ULA con puerto explícito (ej. http://192.168.x.x:11434).",
		fr: "HTTP LAN n'accepte que loopback ou des IP privées RFC1918/IPv6-ULA avec port explicite (ex. http://192.168.x.x:11434).",
	},

	// Plan A2: Personal Instructions (instructions.md) editor card.
	"instr_section_title": {
		zh: "个人指令（instructions.md）",
		tw: "個人指令（instructions.md）",
		en: "Personal Instructions (instructions.md)",
		ja: "個人指示（instructions.md）",
		de: "Persönliche Anweisungen (instructions.md)",
		ko: "개인 지침 (instructions.md)",
		es: "Instrucciones personales (instructions.md)",
		fr: "Instructions personnelles (instructions.md)",
	},
	"instr_desc": {
		zh: "跨会话生效的个人偏好（服从安全与审批规则，最多 2,000 字），会随请求发送给当前 AI 提供商。",
		tw: "跨工作階段生效的個人偏好（服從安全與審批規則，最多 2,000 字），會隨請求發送給目前 AI 提供商。",
		en: "Preferences applied across sessions, always subordinate to safety and approval rules (max 2,000 characters), sent to your active AI provider.",
		ja: "セッションをまたいで適用される好みです（安全・承認ルールが優先、最大 2,000 文字）。有効な AI プロバイダに送信されます。",
		de: "Sitzungsübergreifende Präferenzen, immer den Sicherheits- und Freigaberegeln untergeordnet (max. 2.000 Zeichen), an den aktiven KI-Anbieter gesendet.",
		ko: "세션 전반에 적용되는 선호 사항이며 안전 및 승인 규칙이 항상 우선합니다(최대 2,000자). 활성 AI 제공업체로 전송됩니다.",
		es: "Preferencias para todas las sesiones, siempre subordinadas a las reglas de seguridad y aprobación (máx. 2.000 caracteres), enviadas a tu proveedor de IA activo.",
		fr: "Préférences appliquées à toutes les sessions, toujours soumises aux règles de sécurité et d'approbation (max. 2 000 caractères), envoyées à votre fournisseur IA actif.",
	},
	"instr_placeholder": {
		zh: "例如：回答尽量简洁；遇到报错先定位原因再给出修改步骤……",
		tw: "例如：回答盡量簡潔；遇到報錯先定位原因再給出修改步驟……",
		en: "Example: Keep answers concise. When an error occurs, explain the root cause before suggesting edits.",
		ja: "例：回答は簡潔にしてください。エラー時は原因を特定してから修正手順を示してください。",
		de: "Beispiel: Antworte kurz. Bei Fehlern zuerst die Ursache erklären, dann Lösungsschritte vorschlagen.",
		ko: "예: 답변은 간결하게 해 주세요. 오류가 발생하면 먼저 원인을 설명한 뒤 수정 단계를 안내해 주세요.",
		es: "Ejemplo: Responde de forma concisa. Ante un error, explica la causa antes de proponer cambios.",
		fr: "Exemple : Réponds de façon concise. En cas d'erreur, explique la cause avant de proposer des corrections.",
	},
	"instr_save_btn": {
		zh: "保存",
		tw: "儲存",
		en: "Save",
		ja: "保存",
		de: "Speichern",
		ko: "저장",
		es: "Guardar",
		fr: "Enregistrer",
	},
	"instr_clear_btn": {
		zh: "清空",
		tw: "清空",
		en: "Clear",
		ja: "クリア",
		de: "Leeren",
		ko: "지우기",
		es: "Limpiar",
		fr: "Effacer",
	},
	"instr_open_folder_btn": {
		zh: "打开文件夹",
		tw: "開啟資料夾",
		en: "Open Folder",
		ja: "フォルダを開く",
		de: "Ordner öffnen",
		ko: "폴더 열기",
		es: "Abrir carpeta",
		fr: "Ouvrir le dossier",
	},
	"instr_saved_ok": {
		zh: "已保存至 instructions.md（新会话生效）",
		tw: "已儲存至 instructions.md（新工作階段生效）",
		en: "Saved to instructions.md (applies to new sessions)",
		ja: "instructions.md に保存しました（新しいセッションから反映）",
		de: "In instructions.md gespeichert (gilt für neue Sitzungen)",
		ko: "instructions.md에 저장되었습니다 (새 세션부터 적용)",
		es: "Guardado en instructions.md (se aplica en nuevas sesiones)",
		fr: "Enregistré dans instructions.md (effectif aux nouvelles sessions)",
	},
	"instr_cleared_ok": {
		zh: "已清空个人指令",
		tw: "已清空個人指令",
		en: "Personal instructions cleared",
		ja: "個人指示をクリアしました",
		de: "Persönliche Anweisungen geleert",
		ko: "개인 지침을 지웠습니다",
		es: "Instrucciones personales borradas",
		fr: "Instructions personnelles effacées",
	},
	"instr_save_err": {
		zh: "保存个人指令失败，请检查文件权限或字数限制",
		tw: "儲存個人指令失敗，請檢查檔案權限或字數限制",
		en: "Failed to save instructions — check file permissions or length limit",
		ja: "個人指示の保存に失敗しました。権限または文字数上限を確認してください",
		de: "Speichern fehlgeschlagen — Dateirechte oder Zeichenlimit prüfen",
		ko: "지침 저장 실패 — 파일 권한 또는 길이 제한을 확인하세요",
		es: "Error al guardar las instrucciones — revisa permisos o el límite de caracteres",
		fr: "Échec de l'enregistrement — vérifiez les droits du fichier ou la limite",
	},
	"instr_path_unavailable": {
		zh: "无法定位配置目录",
		tw: "無法定位設定目錄",
		en: "Config directory unavailable",
		ja: "設定フォルダを特定できません",
		de: "Konfigurationsordner nicht verfügbar",
		ko: "설정 폴더를 찾을 수 없습니다",
		es: "Carpeta de configuración no disponible",
		fr: "Dossier de configuration introuvable",
	},
}

func v091Label(lang Language, key string) string {
	entry, ok := v091I18nDict[key]
	if !ok {
		return key
	}
	return entry.pick(lang)
}
