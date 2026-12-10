package domain

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

const GitHubCIRequestLimitCode = "GITHUB_CI_REQUEST_LIMIT"

const MainBranchCommitDescription = "Коммит основной ветки"
const CISampleExplanation = "Балл по полученным запускам. В оценку CI/CD он не входит."
const BranchRulesAuthMessage = "GitHub требует действующую авторизацию для чтения настроек обязательных проверок в этом репозитории."

func (s Sample) CIRunSuccessRatio() (float64, bool) {
	if s.Numerator == nil || s.Denominator == nil || *s.Numerator < 0 ||
		*s.Denominator <= 0 || *s.Numerator > *s.Denominator {
		return 0, false
	}
	return float64(*s.Numerator) / float64(*s.Denominator), true
}

func GitHubCIReason(scope, code string) *Reason {
	return GitHubCIReasonForSample(scope, code, Sample{})
}

func GitHubCIReasonForSample(scope, code string, sample Sample) *Reason {
	if scope == BranchRulesScope && code == CIBranchProtectionReason {
		return &Reason{
			Code:           code,
			Message:        "Защита ветки учитывается в оценке CI/CD.",
			CannotConclude: "GitHub не предоставил настройки обязательных проверок.",
		}
	}
	subject := "запуски GitHub Actions"
	impact := "Доля успешных запусков за весь период неизвестна"
	if scope == BranchRulesScope {
		subject = "правила основной ветки"
		impact = "По истории запусков нельзя узнать, какие проверки обязательны для слияния"
	}

	message := "Не удалось получить все данные GitHub об этом репозитории"
	switch code {
	case "GITHUB_CI_ACCESS_UNAVAILABLE":
		if scope == BranchRulesScope {
			message = "У RepoPulse нет доступа к настройкам обязательных проверок в этом репозитории."
		} else {
			message = "GitHub не дал прочитать запуски Actions. Если используется токен, проверьте его доступ к этому репозиторию и право Actions: read"
		}
	case GitHubCIRequestLimitCode:
		message = "Не удалось получить " + subject
		if scope == ActionsScope && (sample.Collected != nil && *sample.Collected > 0 ||
			sample.Denominator != nil && *sample.Denominator > 0) {
			message = "Удалось получить часть запусков GitHub Actions"
		}
	case "GITHUB_CI_RATE_LIMITED", "GITHUB_CI_RETRY_DEFERRED":
		message = "GitHub попросил повторить запрос позже"
	case "GITHUB_CI_PAGE_LIMIT":
		message = fmt.Sprintf("RepoPulse остановил чтение после %d страниц ответа GitHub API", HTTPPageLimit)
	case "GITHUB_CI_SEARCH_LIMIT":
		message = "GitHub ограничил число запусков, возвращённых за период анализа"
	case "GITHUB_CI_OBJECT_LIMIT":
		message = "Набрано предельное число записей GitHub для одного анализа"
	case "GITHUB_CI_INPUT_LIMIT", "GITHUB_CI_RESPONSE_LIMIT":
		message = "Данные GitHub превысили допустимый объём"
	case "GITHUB_CI_TIMEOUT":
		message = "Не хватило времени, чтобы получить " + subject
	case "GITHUB_CI_STATE_CHANGED_AFTER_WINDOW":
		message = "Часть запусков изменилась после конца периода анализа"
	case "GITHUB_CI_INVALID_RECORD", "GITHUB_CI_CONFLICTING_RECORD", "GITHUB_CI_INVALID_AND_CONFLICTING_RECORDS",
		"GITHUB_CI_INVALID_RESPONSE", "GITHUB_CI_INCONSISTENT_PAGES", "GITHUB_CI_INVALID_PAGINATION", "CI_ACTIONS_INVALID":
		message = "В ответе GitHub есть пропуски или противоречия"
	case "GITHUB_CI_BRANCH_UNAVAILABLE":
		message = "Не удалось определить основную ветку"
	}
	return &Reason{Code: code, Message: message, CannotConclude: impact}
}

func GitHubRequestMessage(status int, operation string) string {
	switch {
	case status == http.StatusUnauthorized:
		return fmt.Sprintf("Для запроса «%s» GitHub требует действующую авторизацию.", operation)
	case status == http.StatusForbidden:
		return fmt.Sprintf("GitHub отказал в доступе при запросе «%s».", operation)
	case status == http.StatusNotFound:
		return fmt.Sprintf("GitHub не предоставил данные по запросу «%s». Эти данные могут быть скрыты при недостаточных правах.", operation)
	case status >= http.StatusInternalServerError:
		return fmt.Sprintf("При запросе «%s» произошёл сбой на стороне GitHub.", operation)
	default:
		return fmt.Sprintf("GitHub не смог обработать запрос «%s».", operation)
	}
}

// Saved reports may still carry the previous text with a numeric HTTP status.
func refreshGitHubRequestMessage(message string) string {
	tail, found := strings.CutPrefix(message, "GitHub вернул HTTP ")
	if !found {
		return message
	}
	rawStatus, tail, found := strings.Cut(tail, " на запрос «")
	if !found {
		return message
	}
	operation, rest, found := strings.Cut(tail, "».")
	if !found {
		return message
	}
	status, _ := strconv.Atoi(rawStatus)
	return GitHubRequestMessage(status, operation) + strings.TrimSuffix(rest, " GitHub может вернуть 404 и при отсутствии доступа.")
}

var gitCollectionMessages = map[string]string{
	"GIT_HTTP_TIMEOUT":         "GitHub не успел ответить на один из запросов Git",
	"GIT_TIME_LIMIT":           "Истекло общее время, отведённое на сбор данных Git",
	"GIT_COMMIT_LIMIT":         "Обход истории остановился на лимите коммитов. Старые коммиты могли не попасть в выборку",
	"GIT_SIZE_LIMIT":           "Объём скачанных данных Git достиг лимита анализа",
	"GIT_PATH_LIMIT":           "В репозитории больше файлов, чем RepoPulse может прочитать за один анализ",
	"GIT_OUTPUT_LIMIT":         "Список файлов или коммитов превысил допустимый объём",
	"GIT_FETCH_FAILED":         "Не удалось скачать данные репозитория, нужные для этой проверки",
	"GIT_REVISION_UNAVAILABLE": "Git не предоставил данные для зафиксированного коммита",
	"GIT_HISTORY_INTERRUPTED":  "Не удалось дочитать историю Git",
	"GIT_TREE_INTERRUPTED":     "Не удалось дочитать список файлов Git",
	"GIT_REFS_INVALID":         "Git вернул противоречивый список веток или тегов",
	"GIT_TREE_INVALID":         "Список файлов Git содержит записи, которые не удалось разобрать",
	"GIT_HISTORY_INVALID":      "История Git содержит записи, которые не удалось разобрать",
	"GIT_HISTORY_MAIN_ONLY":    "Собрана история основной ветки. Для этой проверки также нужны другие ветки и теги",
}

func GitCollectionReason(code string) *Reason {
	message := gitCollectionMessages[code]
	if message == "" {
		message = "Не удалось завершить сбор данных Git для этой проверки"
	}
	return &Reason{Code: code, Message: message, CannotConclude: "Вывод ограничен полученными данными Git"}
}

var legacyReportText = strings.NewReplacer(
	"обязательные проверки в классической защите ветки", "настройки обязательных проверок основной ветки",
	"Коммит основной ветки с подтверждённой датой committer", MainBranchCommitDescription,
	" После 30 суток он составляет около 37 из 100.", "",
	"Файловый признак тестов. Тесты не запускались, покрытие и успешность не измерялись.", "Проверяем, есть ли в репозитории тестовые файлы.",
	"Нельзя подтвердить отсутствие потенциальных секретов или рассчитать SEC_SECRETS по полному охвату", "Совпадения могут быть и в непроверенных коммитах",
	"Доступны не все метрики CI/CD", "Часть данных о CI/CD недоступна",
	"Исчерпан общий бюджет времени на сбор Git", "Не хватило времени, чтобы собрать данные Git",
	"Полнота зависимых показателей не подтверждена", "Некоторые данные Git могли не попасть в отчёт",
)

func userFacingReason(reason *Reason, scope string, sample Sample) *Reason {
	if reason == nil {
		return nil
	}
	if (scope == ActionsScope || scope == BranchRulesScope) && reason.Code == GitHubCIRequestLimitCode {
		return GitHubCIReasonForSample(scope, reason.Code, sample)
	}
	if scope == BranchRulesScope && reason.Code == CIBranchProtectionReason {
		return GitHubCIReason(scope, reason.Code)
	}
	if scope == BranchRulesScope && reason.Code == "GITHUB_CI_ACCESS_UNAVAILABLE" {
		display := GitHubCIReason(scope, reason.Code)
		if strings.HasPrefix(reason.Message, "GitHub вернул HTTP 401 ") ||
			strings.Contains(reason.Message, "требует действующую авторизацию") {
			display.Message = BranchRulesAuthMessage
		}
		return display
	}
	if scope == ActionsScope || scope == BranchRulesScope {
		switch reason.Message {
		case "Данные GitHub CI/CD получены не полностью", "GitHub не дал прочитать правила основной ветки",
			"GitHub не дал прочитать запуски GitHub Actions", "Закончился лимит запросов к GitHub",
			"Достигнут лимит записей при сборе данных GitHub":
			return GitHubCIReason(scope, reason.Code)
		}
	}
	if gitCollectionMessages[reason.Code] != "" {
		switch reason.Message {
		case "Сбор Git ограничен или прерван", "Истекло время отдельного HTTP-запроса Git",
			"Исчерпан общий бюджет времени на сбор Git", "Не хватило времени, чтобы собрать данные Git",
			"Достигнут лимит истории Git по коммитам":
			return GitCollectionReason(reason.Code)
		}
	}
	message := legacyReportText.Replace(reason.Message)
	if scope == ActionsScope || scope == BranchRulesScope {
		message = refreshGitHubRequestMessage(message)
	}
	return &Reason{
		Code:           reason.Code,
		Message:        message,
		CannotConclude: legacyReportText.Replace(reason.CannotConclude),
	}
}

// RefreshPresentation updates the copy returned for saved reports.
func (r *Report) RefreshPresentation() {
	r.PopulateDescriptions()
	r.OverallReason = userFacingReason(r.OverallReason, "", Sample{})
	for i := range r.Sources {
		source := &r.Sources[i]
		source.Reason = userFacingReason(source.Reason, source.Scope, source.Sample)
	}
	for i := range r.Categories {
		category := &r.Categories[i]
		category.Reason = userFacingReason(category.Reason, "", Sample{})
		category.Explanation = legacyReportText.Replace(category.Explanation)
		for j := range category.Metrics {
			metric := &category.Metrics[j]
			scope := ""
			switch metric.Input.ID {
			case "CI_SUCCESS_RATE":
				scope = ActionsScope
				if metric.Input.Status == "partial" && metric.NormalizedScore == nil && metric.SampleScore == nil {
					if ratio, ok := metric.Input.Sample.CIRunSuccessRatio(); ok {
						metric.Input.RawValue = Scalar{value: strconv.FormatFloat(ratio, 'g', -1, 64)}
						metric.SampleScore = new(ratio * 100)
						metric.Explanation = CISampleExplanation
					}
				}
			case "CI_REQUIRED_CHECKS":
				scope = BranchRulesScope
			}
			metric.Input.Reason = userFacingReason(metric.Input.Reason, scope, metric.Input.Sample)
			metric.Explanation = legacyReportText.Replace(metric.Explanation)
			for k := range metric.Input.Evidence {
				evidence := &metric.Input.Evidence[k]
				if evidence.Kind == "commit" {
					evidence.Description = legacyReportText.Replace(evidence.Description)
				}
			}
		}
	}
}
