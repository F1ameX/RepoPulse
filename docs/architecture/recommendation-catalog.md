# Каталог рекомендаций и выбор объяснения

Реализация №18536 использует recommendations-mvp-1.0.0 и
catalog-selection-1.0.0. Расчёт Score завершается независимо от построения
проблем. Catalog.Build получает подтверждённые метрики отчёта и формирует одну
пару finding/recommendation на сработавшее правило, максимум 12 пар.
Метрики со статусами partial, unavailable и not_applicable не создают проблем.
Сведения OSV из неполной выборки остаются в снимке и evidence метрики.

Доступный текст документа №909 задаёт веса и ссылается на каталог, но не
содержит полной таблицы действий, критичности и сложности. Ниже зафиксированы
выбранные значения реализации для сверки с аналитическими эталонами №18534.
Тексты действий, пользы и последствий находятся рядом в catalog/catalog.go.

| Правило | Условие при complete | Критичность | Приоритет | Сложность |
| --- | --- | --- | --- | --- |
| ACT_COMMIT_FREQ | Балл < finding_thresholds.ACT_COMMIT_FREQ | low | low | medium |
| ACT_DAYS_SINCE_LAST | Балл < finding_thresholds.ACT_DAYS_SINCE_LAST | medium | middle | low |
| ACT_TREND | Балл < finding_thresholds.ACT_TREND | low | low | medium |
| DOC_README | false | medium | middle | low |
| DOC_SUPPORT_SHARE | Балл < finding_thresholds.DOC_SUPPORT_SHARE | low | low | low |
| TEST_PRESENCE | false | medium | middle | high |
| SEC_SECRETS | Балл < 100 | high | high | high |
| SEC_VULN_RISK | Балл < 100 | Максимальный уровень сохранённых OSV | high | medium |
| SEC_SAST | false | medium | middle | medium |
| CI_PRESENT | false | medium | middle | medium |
| CI_SUCCESS_RATE | Балл < finding_thresholds.CI_SUCCESS_RATE | medium | middle | medium |
| CI_REQUIRED_CHECKS | false | medium | middle | low |

Finding.id и rule_id равны ID метрики. Recommendation.id имеет вид
recommendation:<ID метрики>, finding_id связывает пару. Evidence одного правила
группируются в одной проблеме. Пустой evidence при подтверждённом отсутствии
файла допустим, основанием остаются метрика и полнота её источника.

## Граница с AI-адаптером №18537

Адаптер получает catalog.Options(report) с парой ID и допустимыми short/expanded.
Оба варианта строятся из каталога и сохранённых оснований. Они не объявляют
потенциальные секреты действительными и не утверждают успешный запуск тестов/SAST.
Адаптер не должен вызываться при пустых findings/recommendations.

JSON-ответ задан в
[схеме](../../contracts/analyzer/v1/explanation-selection.schema.json).
Catalog.ApplySelections(&report, response, actualModel) принимает точный набор
пар текущего отчёта. Порядок ответа произвольный. Чужой ID, повтор, пропуск,
неизвестный variant_id, лишнее поле, дублирующийся JSON-ключ, null вместо
обязательного значения и второй JSON-документ отклоняются. Лимит ответа — 64 KiB.

Проверка всего ответа предшествует применению вариантов. Любая ошибка возвращает
ErrSelection и переводит весь набор на short с ai_invalid_response. Факты,
Score, действия, польза, приоритеты, сложность и связи сохраняются. Успешный
выбор сохраняет ai_catalog_selection и имя реально вызванной модели.
Без вызова модель равна null. Версии сохраняются в Explanation.

Сетевой вызов, настройка провайдера и обработка timeout/unavailable относятся к
№18537. Стандартный запуск Analyzer уже сохраняет short и ai_not_configured.
Для пустого набора сохраняется no_findings.
