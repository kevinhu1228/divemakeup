package ui

import (
	"fmt"
	"strings"

	"github.com/web-casa/divemakeup/internal/config"
)

var v0716Labels = map[string]struct{ zh, tw, en, ja, de, ko, es, fr string }{
	"fetch_models_btn": {
		zh: "拉取可用模型", tw: "拉取可用模型", en: "Fetch models", ja: "モデル一覧を取得",
		de: "Modelle abrufen", ko: "모델 목록 가져오기", es: "Obtener modelos", fr: "Charger les modèles",
	},
	"fetch_models_busy": {
		zh: "正在拉取模型...", tw: "正在拉取模型...", en: "Fetching models...", ja: "モデル取得中...",
		de: "Modelle werden geladen...", ko: "모델 불러오는 중...", es: "Obteniendo modelos...", fr: "Chargement des modèles...",
	},
	"fetch_models_found": {
		zh: "已发现 %d 个可用模型（已自动过滤纯音频模型）",
		tw: "已發現 %d 個可用模型（已自動過濾純音訊模型）",
		en: "Found %d models (audio-only models filtered)",
		ja: "%d 件のモデルを取得（音声専用モデルを除外）",
		de: "%d Modelle gefunden (Nur-Audio-Modelle ausgefiltert)",
		ko: "%d개 모델 발견 (오디오 전용 모델 제외됨)",
		es: "%d modelos encontrados (modelos solo de audio filtrados)",
		fr: "%d modèles trouvés (modèles audio uniquement filtrés)",
	},
	"fetch_models_empty": {
		zh: "未从接口返回可用视觉/对话模型，可继续手动输入模型 ID。",
		tw: "未從介面回傳可用視覺/對話模型，可繼續手動輸入模型 ID。",
		en: "No compatible vision/chat models returned; you can enter a model ID manually.",
		ja: "利用可能な視覚・対話モデルが見つかりませんでした。モデル ID を直接入力できます。",
		de: "Keine passenden Vision-/Chat-Modelle gefunden; Modell-ID manuell eingeben.",
		ko: "호환되는 시각/대화 모델이 없습니다. 모델 ID를 직접 입력하세요.",
		es: "No se devolvieron modelos de visión/chat; puedes introducir el ID manualmente.",
		fr: "Aucun modèle vision/chat compatible renvoyé ; saisissez l'ID manuellement.",
	},
	"fetch_models_need_key": {
		zh: "请先粘贴或保存该平台的 API Key，再拉取可用模型。",
		tw: "請先貼上或儲存該平台的 API Key，再拉取可用模型。",
		en: "Paste or save an API key for this platform before fetching models.",
		ja: "モデルを取得する前に、このプラットフォームの API キーを入力または保存してください。",
		de: "Füge zuerst einen API-Schlüssel für diese Plattform ein oder speichere ihn.",
		ko: "모델 목록을 가져오기 전에 이 플랫폼의 API 키를 입력하거나 저장하세요.",
		es: "Pega o guarda una clave API para esta plataforma antes de obtener modelos.",
		fr: "Collez ou enregistrez une clé API pour cette plateforme avant de charger les modèles.",
	},
	"fetch_models_failed": {
		zh: "拉取模型列表失败：%s",
		tw: "拉取模型清單失敗：%s",
		en: "Failed to fetch models: %s",
		ja: "モデル一覧の取得に失敗しました：%s",
		de: "Modelle konnten nicht abgerufen werden: %s",
		ko: "모델 목록 가져오기 실패: %s",
		es: "Error al obtener modelos: %s",
		fr: "Échec du chargement des modèles : %s",
	},
	"cap_vision": {
		zh: "视觉", tw: "視覺", en: "Vision", ja: "視覚",
		de: "Vision", ko: "시각", es: "Visión", fr: "Vision",
	},
	"cap_reasoning": {
		zh: "推理", tw: "推理", en: "Reasoning", ja: "推論",
		de: "Denken", ko: "추론", es: "Razon.", fr: "Raison.",
	},
	"cap_voice": {
		zh: "语音", tw: "語音", en: "Voice", ja: "音声",
		de: "Sprache", ko: "음성", es: "Voz", fr: "Voix",
	},
	"cap_free": {
		zh: "免费", tw: "免費", en: "Free", ja: "無料",
		de: "Gratis", ko: "무료", es: "Gratis", fr: "Gratuit",
	},
	"cap_text_only": {
		zh: "纯文本", tw: "純文字", en: "Text", ja: "テキスト",
		de: "Text", ko: "텍스트", es: "Texto", fr: "Texte",
	},
	"auto_switched_platform": {
		zh: "已根据密钥前缀自动切换至「%s」",
		tw: "已根據金鑰前綴自動切換至「%s」",
		en: "Detected key prefix and switched to %s",
		ja: "キーの接頭辞から「%s」へ自動切替しました",
		de: "Schlüsselpräfix erkannt und zu %s gewechselt",
		ko: "키 접두사를 인식해 %s(으)로 자동 전환했습니다",
		es: "Prefijo de clave detectado: cambiado a %s",
		fr: "Préfixe de clé détecté : basculé vers %s",
	},
	"moss_voices_title": {
		zh: "MOSS 官方公开音色（点击填入 voice_id）",
		tw: "MOSS 官方公開音色（點擊填入 voice_id）",
		en: "MOSS Public Voices (click to fill voice_id)",
		ja: "MOSS 公式公開ボイス（クリックで voice_id を入力）",
		de: "MOSS Öffentliche Stimmen (Klick füllt voice_id)",
		ko: "MOSS 공개 음성 (클릭하여 voice_id 채우기)",
		es: "Voces públicas de MOSS (clic para rellenar voice_id)",
		fr: "Voix publiques MOSS (cliquer pour remplir voice_id)",
	},
	"moss_voice_mumu": {
		zh: "沐沐 · 中文", tw: "沐沐 · 中文", en: "Mumu (zh-CN)", ja: "沐沐 (中国語)",
		de: "Mumu (zh-CN)", ko: "Mumu (zh-CN)", es: "Mumu (zh-CN)", fr: "Mumu (zh-CN)",
	},
	"moss_voice_nuannuan": {
		zh: "暖暖 · 中文", tw: "暖暖 · 中文", en: "Nuannuan (zh-CN)", ja: "暖暖 (中国語)",
		de: "Nuannuan (zh-CN)", ko: "Nuannuan (zh-CN)", es: "Nuannuan (zh-CN)", fr: "Nuannuan (zh-CN)",
	},
	"moss_voice_osric": {
		zh: "Osric · 英文", tw: "Osric · 英文", en: "Osric (en-US)", ja: "Osric (英語)",
		de: "Osric (en-US)", ko: "Osric (en-US)", es: "Osric (en-US)", fr: "Osric (en-US)",
	},
	"moss_voice_cyril": {
		zh: "Cyril · 英文", tw: "Cyril · 英文", en: "Cyril (en-US)", ja: "Cyril (英語)",
		de: "Cyril (en-US)", ko: "Cyril (en-US)", es: "Cyril (en-US)", fr: "Cyril (en-US)",
	},
	"moss_voice_niles": {
		zh: "Niles · 英文", tw: "Niles · 英文", en: "Niles (en-US)", ja: "Niles (英語)",
		de: "Niles (en-US)", ko: "Niles (en-US)", es: "Niles (en-US)", fr: "Niles (en-US)",
	},
}

func v0716Label(lang Language, key string) string {
	row, ok := v0716Labels[key]
	if !ok {
		return key
	}
	switch lang {
	case LangZH:
		return row.zh
	case LangZHTW:
		return row.tw
	case LangJA:
		return row.ja
	case LangDE:
		return row.de
	case LangKO:
		return row.ko
	case LangES:
		return row.es
	case LangFR:
		return row.fr
	default:
		return row.en
	}
}

func v0716Format(lang Language, key string, args ...any) string {
	return fmt.Sprintf(v0716Label(lang, key), args...)
}

func mossVoiceDisplayLabel(lang Language, voiceID string) string {
	switch strings.TrimSpace(voiceID) {
	case config.DefaultMOSSTTSVoiceZH:
		return v0716Label(lang, "moss_voice_mumu")
	case config.DefaultMOSSTTSVoiceZH2:
		return v0716Label(lang, "moss_voice_nuannuan")
	case config.DefaultMOSSTTSVoiceEN:
		return v0716Label(lang, "moss_voice_osric")
	case config.DefaultMOSSTTSVoiceEN2:
		return v0716Label(lang, "moss_voice_cyril")
	case config.DefaultMOSSTTSVoiceEN3:
		return v0716Label(lang, "moss_voice_niles")
	default:
		return voiceID
	}
}

// modelCapabilityTags returns concise localized capability badge labels for modelID.
func modelCapabilityTags(lang Language, modelID string, platform config.PlatformID, forceFree bool) []string {
	caps := config.InferModelCapabilities(modelID, platform)
	if forceFree {
		caps.FreeTier = true
	}
	var tags []string
	if caps.Vision {
		tags = append(tags, v0716Label(lang, "cap_vision"))
	} else if caps.TextOnly {
		tags = append(tags, v0716Label(lang, "cap_text_only"))
	}
	if caps.Voice {
		tags = append(tags, v0716Label(lang, "cap_voice"))
	}
	if caps.Reasoning {
		tags = append(tags, v0716Label(lang, "cap_reasoning"))
	}
	if caps.FreeTier {
		tags = append(tags, v0716Label(lang, "cap_free"))
	}
	return tags
}
