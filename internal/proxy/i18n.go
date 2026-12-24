package proxy

import (
	"strings"

	"github.com/lazygophers/aidog/internal/router"
)

// The error texts the proxy writes itself, per app locale (Rust aidog_i18n).
var messages = map[string]map[string]string{
	"zh": {"noImage": "分组内没有可用的生图平台：请为平台配置生图模型槽位", "variations": "暂不支持图片变体端点，请使用图片生成或图片编辑端点", "parseJson": "JSON 解析失败", "parseRequest": "请求解析失败", "route": "路由", "upstream": "上游", "plan": "套餐额度已用完", "planResume": "套餐额度已用完，将于 {{time}} 恢复", "balance": "余额不足", "blocked": "请求被中间件规则拦截", "budget": "手动预算已耗尽", "budgetDaily": "预算将在本地午夜重置。", "budgetRolling": "预算将在滚动窗口到期后重置。", "budgetFixed": "预算将在下一个固定窗口边界重置。", "budgetTotal": "总预算已耗尽，请增加或重置限额以恢复。"},
	"en": {"noImage": "no image platform in this group: configure image model slots for a platform", "variations": "image variations are not supported; use image generations or edits", "parseJson": "parse json", "parseRequest": "failed to parse request", "route": "route", "upstream": "upstream", "plan": "Plan quota exhausted", "planResume": "Plan quota exhausted, will resume at {{time}}", "balance": "Insufficient balance", "blocked": "Request blocked by a middleware rule", "budget": "Manual budget exhausted", "budgetDaily": "Budget will reset at local midnight.", "budgetRolling": "Budget will reset after the rolling window elapses.", "budgetFixed": "Budget will reset at the next fixed window boundary.", "budgetTotal": "Total budget exhausted; increase or reset the limit to resume."},
	"ja": {"noImage": "このグループには画像生成プラットフォームがありません：プラットフォームに画像モデルスロットを設定してください", "variations": "画像バリエーションには対応していません。画像生成または画像編集エンドポイントを使用してください", "parseJson": "JSON解析エラー", "parseRequest": "リクエストの解析に失敗", "route": "ルーティング", "upstream": "アップストリーム", "plan": "プランの割り当てを使い切りました", "planResume": "プランの割り当てを使い切りました。{{time}} に再開します", "balance": "残高不足です", "blocked": "リクエストはミドルウェアルールによってブロックされました", "budget": "手動予算を使い切りました", "budgetDaily": "予算は現地の深夜にリセットされます。", "budgetRolling": "予算はローリングウィンドウ経過後にリセットされます。", "budgetFixed": "予算は次の固定ウィンドウ境界でリセットされます。", "budgetTotal": "総予算を使い切りました。制限を増やすかリセットしてください。"},
	"fr": {"noImage": "aucune plateforme d'image dans ce groupe : configurez des emplacements de modèles d'image", "variations": "les variations d'images ne sont pas prises en charge ; utilisez la génération ou la modification d'images", "parseJson": "erreur d'analyse JSON", "parseRequest": "échec de l'analyse de la requête", "route": "routage", "upstream": "amont", "plan": "Quota du forfait épuisé", "planResume": "Quota du forfait épuisé, reprise à {{time}}", "balance": "Solde insuffisant", "blocked": "Requête bloquée par une règle de middleware", "budget": "Budget manuel épuisé", "budgetDaily": "Le budget sera réinitialisé à minuit.", "budgetRolling": "Le budget sera réinitialisé après la fenêtre glissante.", "budgetFixed": "Le budget sera réinitialisé à la prochaine limite de fenêtre fixe.", "budgetTotal": "Budget total épuisé ; augmentez ou réinitialisez la limite."},
	"de": {"noImage": "keine Bildplattform in dieser Gruppe: konfigurieren Sie Bildmodell-Slots für eine Plattform", "variations": "Bildvarianten werden nicht unterstützt; verwenden Sie Bildgenerierung oder Bildbearbeitung", "parseJson": "JSON-Parse-Fehler", "parseRequest": "Anfrage konnte nicht geparst werden", "route": "Routing", "upstream": "Upstream", "plan": "Kontingent des Tarifs aufgebraucht", "planResume": "Kontingent des Tarifs aufgebraucht, Fortsetzung um {{time}}", "balance": "Guthaben unzureichend", "blocked": "Anfrage durch eine Middleware-Regel blockiert", "budget": "Manuelles Budget aufgebraucht", "budgetDaily": "Das Budget wird um Mitternacht zurückgesetzt.", "budgetRolling": "Das Budget wird nach Ablauf des rollierenden Fensters zurückgesetzt.", "budgetFixed": "Das Budget wird an der nächsten festen Fenstergrenze zurückgesetzt.", "budgetTotal": "Gesamtbudget aufgebraucht; erhöhen oder setzen Sie das Limit zurück."},
	"ru": {"noImage": "в группе нет платформы для изображений: настройте слоты моделей изображений", "variations": "вариации изображений не поддерживаются; используйте генерацию или редактирование изображений", "parseJson": "ошибка парсинга JSON", "parseRequest": "не удалось разобрать запрос", "route": "маршрутизация", "upstream": "вышестоящий", "plan": "Квота тарифа исчерпана", "planResume": "Квота тарифа исчерпана, возобновится в {{time}}", "balance": "Недостаточно средств", "blocked": "Запрос заблокирован правилом промежуточного слоя", "budget": "Ручной бюджет исчерпан", "budgetDaily": "Бюджет будет сброшен в полночь.", "budgetRolling": "Бюджет будет сброшен после окончания скользящего окна.", "budgetFixed": "Бюджет будет сброшен на следующей границе фиксированного окна.", "budgetTotal": "Общий бюджет исчерпан; увеличьте или сбросьте лимит."},
	"ar": {"noImage": "لا توجد منصة لتوليد الصور في هذه المجموعة: قم بإعداد خانات نماذج الصور للمنصة", "variations": "تنويعات الصور غير مدعومة؛ استخدم نقطة نهاية توليد الصور أو تعديلها", "parseJson": "خطأ في تحليل JSON", "parseRequest": "فشل تحليل الطلب", "route": "التوجيه", "upstream": "المنبع", "plan": "استُنفدت حصة الباقة", "planResume": "استُنفدت حصة الباقة، وستُستأنف في {{time}}", "balance": "الرصيد غير كافٍ", "blocked": "تم حظر الطلب بواسطة قاعدة الوسيط", "budget": "تم استنفاد الميزانية اليدوية", "budgetDaily": "سيتم إعادة تعيين الميزانية في منتصف الليل.", "budgetRolling": "سيتم إعادة تعيين الميزانية بعد انتهاء النافذة المتدحرجة.", "budgetFixed": "سيتم إعادة تعيين الميزانية عند حدود النافذة الثابتة التالية.", "budgetTotal": "تم استنفاد الميزانية الإجمالية؛ قم بزيادة الحد أو إعادة تعيينه."},
	"es": {"noImage": "no hay plataforma de imágenes en este grupo: configure ranuras de modelos de imagen", "variations": "las variaciones de imágenes no están disponibles; use la generación o edición de imágenes", "parseJson": "error al analizar JSON", "parseRequest": "error al analizar la solicitud", "route": "enrutamiento", "upstream": "origen", "plan": "Cuota del plan agotada", "planResume": "Cuota del plan agotada, se reanudará a las {{time}}", "balance": "Saldo insuficiente", "blocked": "Solicitud bloqueada por una regla de middleware", "budget": "Presupuesto manual agotado", "budgetDaily": "El presupuesto se restablecerá a medianoche local.", "budgetRolling": "El presupuesto se restablecerá tras finalizar la ventana móvil.", "budgetFixed": "El presupuesto se restablecerá en el próximo límite de ventana fija.", "budgetTotal": "Presupuesto total agotado; aumente o restablezca el límite para continuar."},
}

// tr returns the text of key in the language of setting app/locale, English by default.
func (c *call) tr(key string) string {
	var v struct {
		Locale string `json:"locale"`
	}
	router.Setting(c.s.d, "app", "locale", &v)
	l := strings.ToLower(strings.TrimSpace(v.Locale))
	switch l {
	case "zh-cn", "zh_cn", "zh-hans", "zh_hans", "zh":
		l = "zh"
	case "ja-jp", "ja_jp", "fr-fr", "fr_fr", "de-de", "de_de", "ru-ru", "ru_ru", "ar-sa", "ar_sa", "es-es", "es_es":
		l = l[:2]
	}
	if m := messages[l]; m != nil {
		return m[key]
	}
	return messages["en"][key]
}
