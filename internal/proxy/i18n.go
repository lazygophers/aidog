package proxy

import (
	"strings"

	"github.com/lazygophers/aidog/internal/router"
)

// The error texts the proxy writes itself, per app locale (Rust aidog_i18n).
var messages = map[string]map[string]string{
	"zh": {"parseJson": "JSON 解析失败", "parseRequest": "请求解析失败", "route": "路由", "upstream": "上游", "plan": "套餐额度已用完", "planResume": "套餐额度已用完，将于 {{time}} 恢复", "balance": "余额不足"},
	"en": {"parseJson": "parse json", "parseRequest": "failed to parse request", "route": "route", "upstream": "upstream", "plan": "Plan quota exhausted", "planResume": "Plan quota exhausted, will resume at {{time}}", "balance": "Insufficient balance"},
	"ja": {"parseJson": "JSON解析エラー", "parseRequest": "リクエストの解析に失敗", "route": "ルーティング", "upstream": "アップストリーム", "plan": "プランの割り当てを使い切りました", "planResume": "プランの割り当てを使い切りました。{{time}} に再開します", "balance": "残高不足です"},
	"fr": {"parseJson": "erreur d'analyse JSON", "parseRequest": "échec de l'analyse de la requête", "route": "routage", "upstream": "amont", "plan": "Quota du forfait épuisé", "planResume": "Quota du forfait épuisé, reprise à {{time}}", "balance": "Solde insuffisant"},
	"de": {"parseJson": "JSON-Parse-Fehler", "parseRequest": "Anfrage konnte nicht geparst werden", "route": "Routing", "upstream": "Upstream", "plan": "Kontingent des Tarifs aufgebraucht", "planResume": "Kontingent des Tarifs aufgebraucht, Fortsetzung um {{time}}", "balance": "Guthaben unzureichend"},
	"ru": {"parseJson": "ошибка парсинга JSON", "parseRequest": "не удалось разобрать запрос", "route": "маршрутизация", "upstream": "вышестоящий", "plan": "Квота тарифа исчерпана", "planResume": "Квота тарифа исчерпана, возобновится в {{time}}", "balance": "Недостаточно средств"},
	"ar": {"parseJson": "خطأ في تحليل JSON", "parseRequest": "فشل تحليل الطلب", "route": "التوجيه", "upstream": "المنبع", "plan": "استُنفدت حصة الباقة", "planResume": "استُنفدت حصة الباقة، وستُستأنف في {{time}}", "balance": "الرصيد غير كافٍ"},
	"es": {"parseJson": "error al analizar JSON", "parseRequest": "error al analizar la solicitud", "route": "enrutamiento", "upstream": "origen", "plan": "Cuota del plan agotada", "planResume": "Cuota del plan agotada, se reanudará a las {{time}}", "balance": "Saldo insuficiente"},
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
