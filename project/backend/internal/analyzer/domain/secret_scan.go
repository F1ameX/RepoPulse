package domain

// SecretScanReason describes a safe limit or interruption without exposing file contents.
func SecretScanReason(code string) *Reason {
	message := "Не удалось полностью проверить историю на потенциальные секреты"
	switch code {
	case "SECRET_TIME_LIMIT", "SECRET_SCAN_TIME_LIMIT", "GIT_TIME_LIMIT":
		message = "Не хватило времени, чтобы проверить всю историю"
	case "SECRET_BLOB_SIZE_LIMIT":
		message = "Скан остановлен: в истории встретился файл больше 1 МиБ"
	case "SECRET_TOTAL_BYTES_LIMIT", "GIT_BLOB_LIMIT":
		message = "Скан остановлен: достигнут лимит объёма чтения файлов"
	case "SECRET_BINARY_CONTENT":
		message = "Часть коммитов проверена не полностью: в них есть двоичные файлы или файлы, которые нельзя прочитать как UTF-8"
	case "SECRET_SUBMODULE_UNREAD":
		message = "Часть файлов не проверена: история содержит ссылки на подмодули"
	case "SECRET_PATH_UNSUPPORTED":
		message = "Часть файлов пропущена: их пути не поддерживаются проверкой"
	case "SECRET_BLOB_UNREAD", "GIT_BLOB_UNAVAILABLE":
		message = "Скан остановлен: не удалось прочитать один из файлов в истории"
	case "SECRET_TREE_UNAVAILABLE", "GIT_TREE_INTERRUPTED", "GIT_REVISION_UNAVAILABLE":
		message = "Не удалось получить список файлов для одной из ревизий"
	case "SECRET_HISTORY_INCOMPLETE":
		message = "Git не предоставил полный список коммитов для сканирования"
	case "SECRET_HISTORY_READER_UNAVAILABLE", "SECRET_SCAN_NOT_CONFIGURED", "SECRET_SCAN_UNAVAILABLE":
		message = "Сканирование истории недоступно"
	case "SECRET_RULES_UNSUPPORTED":
		message = "Версия правил сканирования не поддерживается"
	default:
		if known := gitCollectionMessages[code]; known != "" {
			message = known
		}
	}
	return &Reason{Code: code, Message: message, CannotConclude: "Совпадения могут быть и в непроверенных коммитах"}
}
