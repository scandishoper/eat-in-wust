package api

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

var catalogSearchAliases = [][2]string{{"番茄", "西红柿"}, {"土豆", "马铃薯"}, {"花菜", "菜花"}}

// Longest words come first so e.g. 麻辣烫 and 面包 stay whole.
var catalogSearchFoodWords = strings.Fields(`麻辣香锅 西红柿 马铃薯 热干面 刀削面 盖浇饭 麻辣烫
牛肉 羊肉 猪肉 鸡肉 鸡蛋 番茄 土豆 花菜 菜花 青椒 香菇 排骨 鱼片 鸡腿 鸡排 豆腐
拉面 拌面 汤面 炒面 米线 米粉 炒粉 盖饭 炒饭 拌饭 米饭 面包 馄饨 饺子 包子 烤鸭 烤肉 奶茶 咖啡 豆浆 酸奶
面 饭 粉`)

const catalogSearchSeparators = ",，、·/()（）:：;；。.!！?？-"

func catalogSearchTrimSpace(c rune) bool {
	// ECMAScript trims a BOM, and does not classify U+0085 as whitespace.
	return c == '\ufeff' || c != '\u0085' && unicode.IsSpace(c)
}

func ecmascriptTrim(value string) string {
	return strings.TrimFunc(value, catalogSearchTrimSpace)
}

func ecmascriptLower(value string) string {
	return cases.Lower(language.Und).String(value)
}

func catalogNormalizeSearch(value string) string {
	lower := ecmascriptLower(norm.NFKC.String(value))
	return strings.Join(strings.FieldsFunc(lower, func(c rune) bool {
		return catalogSearchTrimSpace(c) || strings.ContainsRune(catalogSearchSeparators, c)
	}), " ")
}

func catalogCanonicalSearch(phrase string) string {
	for _, pair := range catalogSearchAliases {
		phrase = strings.ReplaceAll(phrase, pair[1], pair[0])
	}
	return phrase
}

func catalogSearchTerms(normalized string) []string {
	terms, seen := []string{}, map[string]bool{}
	add := func(term string) {
		if term != "" && !seen[term] {
			terms = append(terms, term)
			seen[term] = true
		}
	}
	for _, chunk := range strings.Split(normalized, " ") {
		unknownStart := 0
		for i := range chunk {
			if i < unknownStart {
				continue
			}
			for _, word := range catalogSearchFoodWords {
				if strings.HasPrefix(chunk[i:], word) {
					for _, term := range catalogSegmentUnknown(chunk[unknownStart:i]) {
						add(term)
					}
					add(word)
					unknownStart = i + len(word)
					break
				}
			}
		}
		for _, term := range catalogSegmentUnknown(chunk[unknownStart:]) {
			add(term)
		}
	}
	return terms
}

// Keep an unrecognized compound intact when a word break would turn it into
// unrelated one-character matches.
func catalogSegmentUnknown(chunk string) []string {
	if chunk == "" {
		return nil
	}
	parts := catalogWordBreaks(chunk)
	if len(parts) == 0 {
		return []string{chunk}
	}
	for _, part := range parts {
		if utf8.RuneCountInString(part) < 2 {
			return []string{chunk}
		}
	}
	return parts
}

var catalogSearchLikeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

func catalogSearchSQL(selectSQL, scope, normalized string, terms, contextFields []string, values []any, limit, offset int) (string, []any) {
	values = append([]any(nil), values...)
	bind := func(value any) string { return catalogArg(&values, value) }
	like := func(value string) string {
		return bind("%" + catalogSearchLikeEscaper.Replace(value) + "%")
	}
	normalizedSQL := func(column string) string {
		return "regexp_replace(lower(normalize(COALESCE(source." + column + ", ''), NFKC)), '[[:space:]" + catalogSearchSeparators + "]+', '', 'g')"
	}
	canonicalSQL := func(expression string) string {
		for _, pair := range catalogSearchAliases {
			expression = "replace(" + expression + ", '" + pair[1] + "', '" + pair[0] + "')"
		}
		return expression
	}
	match := func(column, param string) string { return column + " LIKE " + param + ` ESCAPE E'\\'` }
	name := normalizedSQL("name")
	aliasName := canonicalSQL(name)
	phrase := strings.ReplaceAll(normalized, " ", "")
	exact, contains, aliasContains := bind(phrase), like(phrase), like(catalogCanonicalSearch(phrase))
	fields := []string{aliasName}
	for _, field := range contextFields {
		fields = append(fields, canonicalSQL(normalizedSQL(field)))
	}
	literalTerms, aliasTerms, contextTerms := []string{}, []string{}, []string{}
	for _, term := range terms {
		literalTerms = append(literalTerms, match(name, like(term)))
		param := like(catalogCanonicalSearch(term))
		aliasTerms = append(aliasTerms, match(aliasName, param))
		alternatives := make([]string, 0, len(fields))
		for _, field := range fields {
			alternatives = append(alternatives, match(field, param))
		}
		contextTerms = append(contextTerms, "("+strings.Join(alternatives, " OR ")+")")
	}
	const order = "search_rank DESC, average_rating DESC NULLS LAST, rating_count DESC, name, id"
	sql := `WITH matched AS (
		SELECT source.*, CASE
			WHEN ` + name + " = " + exact + ` THEN 600
			WHEN ` + match(name, contains) + ` THEN 500
			WHEN ` + strings.Join(literalTerms, " AND ") + ` THEN 400
			WHEN ` + match(aliasName, aliasContains) + ` OR (` + strings.Join(aliasTerms, " AND ") + `) THEN 300
			ELSE 200 END AS search_rank
		FROM (` + selectSQL + " WHERE TRUE" + scope + `) source
		WHERE ` + match(name, contains) + " OR " + match(aliasName, aliasContains) + " OR (" + strings.Join(contextTerms, " AND ") + `)
	), page AS (SELECT * FROM matched ORDER BY ` + order + " LIMIT " + bind(limit) + " OFFSET " + bind(offset) + `)
	SELECT (SELECT count(*)::int FROM matched),
		COALESCE((SELECT json_agg(page ORDER BY ` + order + ") FROM page), '[]'::json)"
	return sql, values
}

// Zod number coercion accepts integer-valued decimal/exponent notation.
func catalogProductionInt(q url.Values, key string, fallback, minValue, maxValue int) (int, bool) {
	values, ok := q[key]
	if !ok {
		return fallback, true
	}
	if len(values) != 1 {
		return 0, false
	}
	text := strings.TrimFunc(values[0], catalogSearchTrimSpace)
	number := 0.0
	var err error
	if text != "" {
		lower := strings.ToLower(text)
		switch {
		case strings.ContainsRune(lower, '_'):
			return 0, false
		case strings.HasPrefix(lower, "0x"), strings.HasPrefix(lower, "0b"), strings.HasPrefix(lower, "0o"):
			u, parseErr := strconv.ParseUint(lower, 0, 64)
			number, err = float64(u), parseErr
		case strings.ContainsAny(lower, "xp"):
			return 0, false
		default:
			number, err = strconv.ParseFloat(text, 64)
		}
	}
	if err != nil || number != math.Trunc(number) || number < float64(minValue) || number > float64(maxValue) || number >= float64(math.MaxInt64) {
		return 0, false
	}
	return int(number), true
}

func catalogSearchDishProjection(row catalogRow) map[string]any {
	canteen, floor, stall := catalogString(row["canteen_name"]), catalogString(row["floor_name"]), catalogString(row["stall_name"])
	address := strings.TrimFunc(catalogString(row["stall_address"]), catalogSearchTrimSpace)
	location := catalogOr(canteen, "食堂待补充") + " · " + catalogOr(floor, "楼层待补充") + " · " + catalogOr(stall, "窗口待补充")
	if address != "" {
		location = address + " · " + catalogOr(stall, "窗口待补充")
	}
	return map[string]any{
		"id": catalogString(row["id"]), "name": catalogString(row["name"]), "initial": catalogInitial(row["name"]),
		"price": catalogNumber(row["price"]), "unit": catalogDefault(row["unit"], "份"), "stallName": stall,
		"stallAddress": address, "floorName": floor, "locationText": location,
		"cover": catalogCover(row["cover_media_id"]), "rating": catalogRating(row["average_rating"]), "ratingCount": catalogNumber(row["rating_count"]),
	}
}

func catalogSearchStallProjection(row catalogRow) map[string]any {
	canteen := catalogDefault(row["canteen_name"], "未知食堂")
	floor := catalogOr(catalogString(row["floor_name"]), "未知楼层")
	address := strings.TrimFunc(catalogString(row["address"]), catalogSearchTrimSpace)
	return map[string]any{
		"id": catalogString(row["id"]), "name": catalogString(row["name"]), "description": catalogString(row["description"]),
		"address": address, "canteenName": canteen, "floorName": floor, "locationText": catalogOr(address, canteen+" · "+floor),
	}
}

func (a *App) catalogProductionSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	keyword := strings.TrimFunc(q.Get("q"), catalogSearchTrimSpace)
	canteen, floor := strings.TrimFunc(q.Get("canteenId"), catalogSearchTrimSpace), strings.TrimFunc(q.Get("floorId"), catalogSearchTrimSpace)
	if keyword == "" || len(utf16.Encode([]rune(keyword))) > 32 ||
		q.Has("canteenId") && !catalogValidID(canteen) || q.Has("floorId") && (!catalogValidID(floor) || canteen == "") {
		catalogBad(w, r, "Invalid search query")
		return
	}
	normalized := catalogNormalizeSearch(keyword)
	terms := catalogSearchTerms(normalized)
	if normalized == "" || len(terms) > 16 {
		catalogBad(w, r, "Invalid search query")
		return
	}
	for _, key := range []string{"q", "canteenId", "floorId", "scopes", "type"} {
		if len(q[key]) > 1 {
			catalogBad(w, r, "Invalid search query")
			return
		}
	}
	kind := "all"
	if q.Has("type") {
		kind = q.Get("type")
	}
	limit, validLimit := catalogProductionInt(q, "limit", 20, 1, 50)
	offset, validOffset := catalogProductionInt(q, "offset", 0, 0, 1000000)
	if !validLimit || !validOffset || (kind != "all" && kind != "dishes" && kind != "stalls") {
		catalogBad(w, r, "Invalid search query")
		return
	}
	scopes, err := parseCatalogScopes(q, true)
	if err != nil {
		catalogBad(w, r, err.Error())
		return
	}
	values := []any{}
	where := ""
	if canteen != "" {
		where += " AND c.external_id = " + catalogArg(&values, canteen)
	}
	if floor != "" {
		where += " AND f.external_id = " + catalogArg(&values, floor)
	}
	where += catalogScopeSQL(scopes, &values)

	result := map[string]any{"dishes": []catalogRow{}, "stalls": []catalogRow{}, "filterVersion": 2, "searchVersion": 1}
	total := 0
	queries := []struct {
		item, page, sql string
		fields          []string
		mapper          func(catalogRow) map[string]any
	}{
		{"dishes", "dishPage", catalogDishColumns + ", c.name AS canteen_full_name" + catalogDishFrom,
			[]string{"stall_name", "canteen_name", "canteen_full_name", "floor_name", "stall_address"}, catalogSearchDishProjection},
		{"stalls", "stallPage", a.catalogStallSelect(true), []string{"canteen_name", "canteen_short_name", "floor_name", "address"}, catalogSearchStallProjection},
	}
	for _, query := range queries {
		if kind != "all" && kind != query.item {
			continue
		}
		sql, args := catalogSearchSQL(query.sql, where, normalized, terms, query.fields, values, limit, offset)
		var count int
		var raw json.RawMessage
		if err := a.DB.QueryRow(r.Context(), sql, args...).Scan(&count, &raw); err != nil {
			catalogFail(w, r)
			return
		}
		var rows []catalogRow
		if err := json.Unmarshal(raw, &rows); err != nil {
			catalogFail(w, r)
			return
		}
		var nextOffset any
		if next := offset + len(rows); next < count {
			nextOffset = next
		}
		result[query.item] = catalogMaps(rows, query.mapper)
		result[query.page] = map[string]any{"total": count, "nextOffset": nextOffset}
		total += count
	}
	result["total"] = total
	if canteen != "" {
		result["scopeCanteenId"] = canteen
	}
	if floor != "" {
		result["scopeFloorId"] = floor
	}
	writeData(w, result)
}
