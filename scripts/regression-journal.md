# Журнал регрессий Terox

Запуск из корня: `make regression`. Нужны Go с поддержкой race, Node.js и зависимости
из gui/frontend, PostgreSQL с pg_stat_statements и утилитами initdb, pg_ctl, psql.
Порты 55432, 6432 и 5433 должны быть свободны. Проверка использует временные БД
на loopback и отдельный XDG_CONFIG_HOME. Она запускает go vet и, если установлен,
golangci-lint без ограничения повторов. Собранный CLI дополнительно проверяется
отдельным процессом: коды 0, 1, 2, план и отклонение пустой миграции. Desktop проверяется через Go API,
реальные ответы БД и тесты JS, без запуска окна. Сборка не устанавливает приложение.

Каждый пункт ссылается на **точные имена** тестов. Перед исправлением добавьте
проверку, воспроизведите сбой, после исправления запустите её и полный прогон.
Для новой строки дополните таблицу и число строк в scripts/check-regressions.mjs.
Скрипт сверяет журнал с фактическим прогоном, а не с наличием теста в исходниках.
Пропуск, отсутствующая строка или ссылка останавливают проверку. Успешный прогон
подтверждает перечисленные сценарии, но не исключает других ошибок.

Номера групп соответствуют проходам аудита. Один тест может проверять несколько сценариев.

## A1. Аудит 1

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A1.1 | Ревизия миграции и resume | `TestLiveCLIRevisionExportAndPrecision`<br>`TestLiveGUI/audit_regressions/migration_revision_confirmation_and_catalog` |
| A1.2 | Цель показа и запуска этапа | `a migration stage keeps its tab target and options when another tab is opened meanwhile`<br>`the confirmed stage is fresh, and a failed canary never advances` |
| A1.3 | Числовая метка и позиция | `TestSavedPositionBeforeLabelCollision`<br>`position one survives serialization when the first shard is named 1` |
| A1.4 | Запрет расширения неудачного canary | `the confirmed stage is fresh, and a failed canary never advances`<br>`TestLiveGUI/migration_canary_and_resume` |
| A1.5 | Многострочная история | `TestHistoryRoundTripAcrossEditors` |
| A1.6 | Один оператор в EXPLAIN | `TestLiveGUI/audit_regressions/plain_explain_and_guarded_analyze`<br>`TestLiveGUI/explain_refuses_several_statements_and_can_be_stopped` |
| A1.7 | Конкурентные обновления журнала | `TestRevisionLockAndAtomicStages` |
| A1.8 | Активная сборка индекса исключена из heal | `TestLiveGUI/audit_regressions/active_index_is_not_a_heal_candidate` |
| A1.9 | Пакет останавливается после ошибки или отказа | `batches stop on rejected writes, partial failures and all-shard SQL errors` |
| A1.10 | Кворум различает границы ячеек и усечение | `TestQuorumDoesNotCountTruncationOrAmbiguousCells` |
| A1.11 | Точность JSON в обоих клиентах | `TestLiveCLIRevisionExportAndPrecision`<br>`TestLiveGUI/audit_regressions/preserve_target_and_json` |
| A1.12 | Неполный экспорт запрещён | `TestLiveCLIRevisionExportAndPrecision` |
| A1.13 | Единая проверка конфига | `TestAllCatalogPathsGateInvalidConfig`<br>`TestGateBlocksAllEntrypointsEqually` |
| A1.14 | Допустимый формат серверных таймаутов | `TestFirstRegistrationAndPGDurations`<br>`TestLiveGUI/recheck/timeout_range` |
| A1.15 | Фоновые запросы не меняют таймаут | `TestLiveGUI/audit_regressions/timeout_isolation`<br>`TestLiveGUI/statement_timeout_survives_impact_preview` |
| A1.16 | Частичный find не меняет цель | `TestLiveGUI/audit_regressions/preserve_target_and_json` |
| A1.17 | Подстановка параметров привязана к вкладке | `a late parameter binding cannot move SQL to another tab or selector` |
| A1.18 | Предпросмотр проверяет дедлайн и журнал | `TestPreviewRejectsUnboundedProdAndBrokenLedger` |
| A1.19 | Точный порядок bigint | `TestLiveCLIRevisionExportAndPrecision`<br>`sorting is numeric for bigint values and keeps NULL last in both directions` |
| A1.20 | Экспорт сохраняет NULL и исходный файл | `grid export keeps NULL, empty text and the types of sorted rows`<br>`TestGridTypesAndFailedReplacement` |
| A1.21 | Столбцы потока по имени и вхождению | `live rows match columns by name and occurrence, not position` |
| A1.22 | Ошибки и усечение не доказывают равенство | `identical DDL errors and truncated data are not an equality verdict`<br>`sums below one millionth remain exact` |
| A1.23 | Селектор после find | `TestLiveGUI/audit_regressions/preserve_target_and_json`<br>`find saves its selected shard in the original SQL tab context` |
| A1.24 | Подтверждённый ANALYZE | `TestLiveGUI/audit_regressions/plain_explain_and_guarded_analyze` |
| A1.25 | Первый запуск без конфига | `TestFirstRegistrationAndPGDurations` |
| A1.26 | Сброс и ручное обновление каталога | `TestNumericShardAndCatalogReset`<br>`TestLiveGUI/audit_regressions/manual_catalog_refresh`<br>`TestLiveGUI/audit_regressions/migration_revision_confirmation_and_catalog` |
| A1.27 | Unicode и длинные dollar-теги | `long and Unicode dollar tags keep semicolons and cursor positions`<br>`TestLiveGUI/recheck/statement_boundaries` |
| A1.28 | Разработка без готового dist | `TestDevBuildDoesNotEmbedGeneratedAssets` |

## A2. Аудит 2

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A2.1 | Force на другой цели не снимает неопределённость | `TestLiveGUI/recheck/unrelated_force_after_lost_reply`<br>`TestPendingSurvivesForceOnAnotherShardAndRevision` |
| A2.2 | Reload не подменяет подключение | `reload cannot reinstall the shards of another connection into a reused empty tab` |
| A2.3 | Версия и физическая БД | `TestLiveGUI/recheck/line_endings_in_literal`<br>`TestLiveGUI/recheck/mixed_legacy_ledger`<br>`TestLiveGUI/recheck/same_label_different_database` |
| A2.4 | Запоздалый canary не продвигает новый файл | `late canary cannot advance a renamed, edited or retargeted draft` |
| A2.5 | Конец комментария CR ограничивает оператор | `TestLiveGUI/recheck/statement_boundaries`<br>`CR, LF and CRLF end a line comment; trailing comments are not statements` |
| A2.6 | Массивы JSON и кворум | `TestLiveGUI/recheck/json_array_precision_and_quorum` |
| A2.7 | Отсутствующее поле не равно NULL | `TestLiveGUI/recheck/schema_before_merge`<br>`merged NULLs never prove equality across different schemas` |
| A2.8 | Комментарий после точки с запятой | `TestLiveGUI/recheck/statement_boundaries`<br>`CR, LF and CRLF end a line comment; trailing comments are not statements` |
| A2.9 | Диапазон таймаута | `TestLiveGUI/recheck/timeout_range`<br>`TestTimeoutRejectsOverflowBeforeChangingSession` |
| A2.10 | Подтверждение читающей миграции | `TestLiveGUI/recheck/read_migration_confirmation`<br>`migration uses rollout confirmation even when PlanQuery classifies SELECT as a read` |
| A2.11 | Частичная нетранзакционная миграция | `TestLiveGUI/recheck/nontransactional_partial`<br>`partial autocommit cannot leave force armed for another press` |

## A3. Аудит 3

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A3.1 | Смена метки одной БД | `TestLiveCLIRebindAndStreamSchema`<br>`TestLiveGUI/recheck/revision_cycle_and_endpoint_alias` |
| A3.2 | Чередование версий на разных целях | `TestLiveGUI/recheck/revision_cycle_and_endpoint_alias`<br>`TestFailedRevisionRetainsLastConfirmedEndpoint` |
| A3.3 | Поздний find не меняет подтверждение | `late find cannot redirect maintenance; manual target change invalidates approval` |
| A3.4 | Перенос и параллельное сохранение наборов | `TestShardSetsMergeStaleWritesAndDeletes`<br>`shard set transfer keeps failed and pending entries on the original connection` |
| A3.5 | Изменение схемы при повторном экспорте | `TestLiveCLIRebindAndStreamSchema` |
| A3.6 | Разные размерности и NULL в массивах | `array dimensions and SQL NULL markers participate in comparison, not export`<br>`pinned result with a missing column cannot equal a projected NULL`<br>`TestLiveGUI/recheck/non_json_arrays_and_binary_grid` |
| A3.7 | Дополнение: точные суммы CLI | `TestLiveCLIMergeSpecialAndExactAggregate` |
| A3.8 | Изменение batch, canary и force | `changing batch invalidates both preview and pending migration approval`<br>`changing canary invalidates both preview and pending migration approval`<br>`changing reapply invalidates both preview and pending migration approval` |
| A3.9 | Ведущие нули таймаута | `TestLiveGUI/recheck/timeout_range` |
| A3.10 | План явного повтора после сбоя | `TestLiveGUI/recheck/nontransactional_partial` |
| A3.11 | Порядок чисел и специальных значений | `TestLiveCLIMergeSpecialAndExactAggregate`<br>`numeric grid order handles PostgreSQL special values in both directions` |
| A3.12 | Коллизии служебных имён | `TestLiveGUI/recheck/ddl_and_provenance`<br>`live provenance avoids repeated reserved column names` |
| A3.13 | Старые колонки не попадают в новый каталог | `TestLiveGUI/recheck/late_columns_after_ddl` |

## A4. Аудит 4

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A4.1 | Состояние сессии после файла | `TestLiveGUI/recheck/unwrapped_file_session_and_commit`<br>`TestLiveFileRecoveryAndComparison` |
| A4.2 | Ошибка после COMMIT | `TestLiveGUI/recheck/unwrapped_file_session_and_commit`<br>`TestLiveFileRecoveryAndComparison` |
| A4.3 | Незакрытая транзакция | `TestLiveGUI/recheck/unwrapped_file_session_and_commit`<br>`TestLiveFileRecoveryAndComparison` |
| A4.4 | Невалидный первый индекс | `TestLiveGUI/recheck/invalid_first_index`<br>`TestLiveFileRecoveryAndComparison` |
| A4.5 | Старый журнал и новая метка | `TestLiveGUI/recheck/legacy_relabel`<br>`TestV3ResumeAfterRelabelAndPartialReapply` |
| A4.6 | Потерянный ответ COMMIT в COPY | `TestLiveLostCopyCommitReply`<br>`TestCopyUnconfirmedDoesNotPromiseRollback` |
| A4.7 | Структура массивов и кворум | `TestLiveGUI/recheck/non_json_arrays_and_binary_grid`<br>`TestLiveQuorumAndAggregateTypes` |
| A4.8 | Байты bytea | `TestLiveGUI/recheck/non_json_arrays_and_binary_grid`<br>`binary values, nested arrays and text boundaries retain separate variants` |
| A4.9 | Кворум NaN | `TestLiveQuorumAndAggregateTypes` |
| A4.10 | Расхождение видно в envelope | `TestLiveQuorumAndAggregateTypes` |
| A4.11 | Тип суммы и дрейф типов | `TestLiveQuorumAndAggregateTypes`<br>`TestLiveFileRecoveryAndComparison` |
| A4.12 | Типы закреплённого результата | `pinned results include PostgreSQL OID and typmod even without rows` |
| A4.13 | Сравнение типов, ограничений и DEFAULT | `TestLiveFileRecoveryAndComparison` |
| A4.14 | CSV различает NULL и пустую строку | `TestLiveFileRecoveryAndComparison` |
| A4.15 | Повтор COPY TO требует подтверждения | `TestLiveGUI/recheck/copy_to_confirmation`<br>`COPY TO confirms the destination on every run, including a reused path` |
| A4.16 | Параллельное сохранение SQL | `TestSavingFromStaleSession` |
| A4.17 | Старое окно не затирает конфиг | `TestSettingsCannotRemoveAnotherClientsCluster` |

## A5. Аудит 5

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A5.1 | Сбой canary не отменяет прежний успех | `TestLiveFifthAuditCLI/canary_revision`<br>`TestLiveGUI/fifth/failed_canary_does_not_forget_A` |
| A5.2 | Невалидный индекс даже без CONCURRENTLY | `TestLiveFifthAuditCLI/invalid_index_and_drift`<br>`TestLiveGUI/fifth/partial_script_and_invalid_index` |
| A5.3 | Конфликт имён при переносе canary | `TestImportShardSetConflict`<br>`TestFifthAuditShardSetImport`<br>`legacy canary with the same name cannot overwrite the shared selector` |
| A5.4 | Сохранение не подтверждает чужой SQL | `TestFifthAuditUnrelatedSaveDoesNotReviewOtherSQL`<br>`TestLiveFifthAuditCLI/review_changed_write` |
| A5.5 | Частичное выполнение файла | `TestLiveGUI/fifth/partial_script_and_invalid_index` |
| A5.6 | Reload во время сохранения настроек | `TestLiveGUI/fifth/reload_during_save` |
| A5.7 | Удаление изменённого SQL | `TestFifthAuditLibraryConflict`<br>`library deletion passes the reviewed SQL even when a refresh races the dialog` |
| A5.8 | Разрешение записи не переходит между вкладками | `write approval cannot move from stage to a production tab` |
| A5.9 | Watch не повторяет отменённую запись | `Watch never confirms writes or schedules retries after a refused start` |
| A5.10 | Запуск привязан к показанному файлу | `TestLiveFifthAuditCLI/changed_preview`<br>`TestLiveGUI/fifth/raw_file_preview_matches_applied_bytes`<br>`raw include binds the approved file to the actual dry-run` |
| A5.11 | Часовые пояса, порядок и кворум | `TestLiveGUI/fifth/time_zones_and_arrays`<br>`timestamp grid orders instants, preserves microseconds and leaves text untouched`<br>`timestamp comparison and pinned results compare instants, not server zones` |
| A5.12 | Поддержанные массивы | `TestLiveFifthAuditCLI/array_and_output`<br>`TestLiveGUI/fifth/time_zones_and_arrays` |
| A5.13 | Сравнение схем и DDL | `TestLiveFifthAuditCLI/invalid_index_and_drift`<br>`TestLiveGUI/fifth/partial_script_and_invalid_index` |
| A5.14 | Ничья при сравнении | `DDL comparison names a majority only when more than half agree`<br>`no arbitrary outliers on tied shards, totals retain exponential values` |
| A5.15 | Точные суммы и средние | `selection sums and means use exact coefficients, including exponents` |
| A5.16 | Ошибка вывода таблицы и плана | `TestLiveFifthAuditCLI/array_and_output` |

## A6. Аудит 6

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A6.1 | Find и метка с запятой | `TestLiveSixthAuditCLI/find_only_matching_position`<br>`TestLiveGUI/sixth`<br>`find with a comma in the database name uses the exact position` |
| A6.2 | Старый PID после Reload | `reload invalidates PID menus, pending termination and tool generations` |
| A6.3 | Просмотр изменений SQL и переносов | `TestSixthAuditReview`<br>`TestLiveSixthAuditCLI/review_changed_write` |
| A6.4 | Переименованный индекс | `TestLiveSixthAuditCLI/index_renames` |
| A6.5 | Предупреждение о повторе версии | `TestLiveGUI/sixth`<br>`force warns about a second application even after a different revision failed` |
| A6.6 | Reload обновляет наборы и отсеивает ответы | `reload refreshes sets and ignores late command, maintenance, quick find and plan` |
| A6.7 | Отзыв запоздалого разрешения записи | `reconciliation revokes a late write_mode_default grant after switching off` |
| A6.8 | Защита редактируемой версии запроса | `save checks SQL from opening the tab, not a later library refresh`<br>`TestFifthAuditLibraryConflict` |
| A6.9 | Конечный хост диапазона | `TestSixthAuditConfig` |
| A6.10 | Второй документ конфига YAML | `TestSixthAuditConfig` |
| A6.11 | Ошибки каталога не означают равенства | `TestLiveSixthAuditCLI/catalog_failures` |
| A6.12 | Политики RLS и состояние триггера | `TestLiveSixthAuditCLI/drift_and_plans` |
| A6.13 | Процедуры и значения enum | `TestLiveSixthAuditCLI/drift_and_plans` |
| A6.14 | Локальный DEFAULT секции | `TestLiveGUI/fifth/sixth_ddl` |
| A6.15 | Ничья планов EXPLAIN | `TestLiveSixthAuditCLI/drift_and_plans`<br>`equal plan groups are alternatives, not a majority and outlier` |
| A6.16 | Пробелы и регистр в SQL эталона | `baseline comparison does not normalize literal case or spaces` |
| A6.17 | Временные зоны и равенство моментов | `TestLiveGUI/fifth/time_zones_and_arrays/sixth_time`<br>`timestamp comparison and pinned results compare instants, not server zones` |
| A6.18 | Год 10000 в timestamptz | `TestLiveGUI/fifth/time_zones_and_arrays/sixth_time` |
| A6.19 | Сортировка физических столбцов | `table sort sends only physical column names to PostgreSQL` |
| A6.20 | Поиск по отображаемому числу | `TestLiveSixthAuditCLI/grep_and_output` |
| A6.21 | Ошибка вывода при частичной ошибке шардов | `TestLiveSixthAuditCLI/grep_and_output` |

## A7. Повторная проверка

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A7.1 | Ошибка после max_rows не считается успешным чтением | `TestScanRowsErrOnTruncate`<br>`TestLiveSeventhCLI/0`<br>`TestLiveSeventhCLI/0..1`<br>`TestLiveGUI/seventh/late_error` |
| A7.2 | Команда run возвращает ошибку при отказе, сбое чтения или записи | `TestLiveSeventhCLI/0`<br>`TestLiveSeventhCLI/0..1` |
| A7.3 | Отмена чтения до fanout действует на всю группу | `TestLiveSeventhCLI/0..1` |
| A7.4 | Watch не принимает переполнение и пакет SQL | `TestWatchIntervalOverflow`<br>`TestLiveSeventhCLI/watch_boundary` |
| A7.5 | Покрытие таблиц и колонок с последующих шардов, включая загрузку из дерева | `TestLiveGUI/seventh`<br>`SQL completion shows coverage alongside the column type`<br>`TestLiveGUI/recheck/late_columns_after_ddl` |
| A7.6 | Пустые файлы и комментарии не записываются как миграция | `TestLiveSeventhCLI/empty_migration`<br>`TestLiveGUI/seventh/empty_migration` |
| A7.7 | Последняя закрытая вкладка отключает запись | `closing the final editor also turns off global write mode` |
| A7.8 | Десятичные позиции и проверка состава цели | `shard selectors match CLI decimal syntax and never widen stale positions` |
| A7.9 | Устаревший выбор шардов не применяется к другой вкладке | `old shard picker cannot apply to another connection or tab` |
| A7.10 | Смена шардов отменяет устаревшие Quick, план и подтверждение ANALYZE | `changed shard selection invalidates quick results, plans and pending analyze` |
| A7.11 | Точное сопоставление метки и базы при работе с PID и сравнении | `row actions resolve exact labels and refuse ambiguous database paths`<br>`a slash in a label must not hide an empty shard`<br>`row actions on a real activity table target the shard of the row, and only on its own cluster` |
| A7.12 | Обычный столбец shard не служит признаком fanout | `physical shard column is data in a single-shard result` |
| A7.13 | Сортировка расширенных годов, смена года при переходе в UTC | `extended timestamp years sort chronologically without Date range limits`<br>`equal instants spanning a five digit year compare equal`<br>`TestLiveGUI/fifth/time_zones_and_arrays/sixth_time` |
| A7.14 | Сумма по неполной схеме содержит предупреждение с покрытием | `TestLiveSeventhCLI/aggregate_coverage` |
| A7.15 | Сохранение не теряет второй документ и неизвестные поля YAML | `TestRejectAmbiguousSnapshots`<br>`TestSixthAuditConfig` |
| A7.16 | Пустой или неоднозначный селектор набора не превращается в all | `TestRejectAmbiguousSnapshots` |
| A7.17 | Версия null в журнале не считается актуальной | `TestRejectAmbiguousSnapshots` |
| A7.18 | Сохранение и удаление набора сравнивают показанную версию | `TestShardSetConflictAcrossClients`<br>`TestReviewedShardSet`<br>`shard set changes send the displayed selector, not a later reload` |
| A7.19 | Общий атомарный экспорт, ошибка записи CSV и смена схемы | `TestCSVStreamReportsWriterFailure`<br>`TestLiveCLIRebindAndStreamSchema`<br>`TestAtomicWriteFileErrorLeavesDestinationUntouched` |
| A7.20 | План и исполнение чтения принимают одинаковые границы SQL | `TestPlanMatchesReadBoundaries`<br>`TestLiveGUI/recheck/statement_boundaries` |
| A7.21 | После смены настроек старая запись и сессия инструмента не запускаются | `TestLiveGUI/seventh/stale_write` |
| A7.22 | COPY TO без разрешения не заменяет появившийся файл или ссылку | `TestCopyPublishConflict`<br>`TestLiveSeventhCLI/copy_destination`<br>`TestLiveGUI/recheck/copy_to_confirmation`<br>`TestLiveCopyRoundTrip` |
| A7.23 | При сбое вывода REPL возвращает ошибку, а не запускает непоказанный SQL | `TestLiveSeventhCLI/output_failure`<br>`TestStickyRendererFailure`<br>`TestLiveSixthAuditCLI/grep_and_output` |
| A7.24 | Точка внутри имени схемы, таблицы или колонки не склеивает счётчики шардов | `TestLiveGUI/seventh/dotted_identifiers`<br>`TestCoverageDistinguishesDottedNames` |

## A8. Повторный аудит CLI и Desktop

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A8.1 | Ctrl+C после yes не подтверждает операцию | `TestEighthInterruptedPrompt/confirmation` |
| A8.2 | Отмена ввода параметра и EOF отличаются от явно введённой пустой строки | `TestEighthInterruptedPrompt/bind` |
| A8.3 | Пустой или прерванный ввод не выбирает все шарды и не снимает таймаут | `TestEighthInterruptedPrompt/required` |
| A8.4 | Вычитание отрицательного параметра не превращает остаток SQL в комментарий | `TestLiveEighthCLI/signed_parameter`<br>`TestLiveGUI/eighth/signed_parameter` |
| A8.5 | Отсутствующее значение не стирает параметр, ошибка моста не запускает исходный SQL | `TestIncompleteBindingKeepsPlaceholder`<br>`parameter bridge errors stop execution instead of falling back to raw SQL` |
| A8.6 | Позиционные и именованные параметры не получают общее значение и не меняют подписи | `positional parameters never alias explicit named parameters`<br>`parameter labels retain the original positional and named spelling` |
| A8.7 | Форматирование сохраняет содержимое многострочных литералов и перенос между строковыми константами | `formatting preserves multiline literal bytes and continued strings` |
| A8.8 | Форматирование сохраняет параметры, разделение знаков минус и границы комментариев | `formatting keeps named parameters and separate minus signs`<br>`formatting preserves comment boundaries before cast and after a sign` |
| A8.9 | Форматирование и подстановка учитывают длинный и Unicode dollar-тег, а также CR | `formatter and binding agree on dollar quotes and CR line comments` |
| A8.10 | Незакрытый блочный комментарий после точки с запятой не завершает ввод | `TestInputComplete` |
| A8.11 | Неудачный connect сохраняет прошлый результат, потоковый экспорт и снимок нагрузки | `TestLiveEighthCLI/rollback_target` |
| A8.12 | Неудачный выбор цели не меняет список шардов в сессии команд и автодополнения Desktop | `TestGUICommandSessionRestoresFailedTarget/run`<br>`TestGUICommandSessionRestoresFailedTarget/complete` |
| A8.13 | Смена конфигурации отменяет устаревшие план, оценку и запуск даже после повторного включения записи | `TestLiveGUI/eighth/stale_plan`<br>`config change during planning or approval stops a stale query before dispatch`<br>`query passes its reviewed configuration to both impact preview and execution` |
| A8.14 | Регистрация кластера не сохраняет изменённую или закрытую форму после предпросмотра | `cluster registration cannot submit edited or dismissed preview` |
| A8.15 | Пустые лимиты строк и параллельности не означают отсутствие ограничений | `blank execution limits never silently become unlimited` |
| A8.16 | Неверный размер этапа не расширяет миграцию на оставшиеся шарды, в том числе после перезапуска | `TestEighthOptions/batch`<br>`TestLiveGUI/eighth/negative_batch`<br>`invalid batch cannot expand a migration stage to all shards`<br>`invalid saved batch never becomes a request for all remaining shards` |
| A8.17 | SELECT без столбцов сохраняет строки на одном и нескольких шардах, в том числе при повторном экспорте | `TestLiveEighthCLI/zero_columns`<br>`TestLiveGUI/eighth/zero_columns`<br>`TestLiveEighthCLI/zero_column_export` |
| A8.18 | Расширенные годы в timestamp, tsrange и массивах не ломают чтение и кворум | `TestLiveEighthCLI/timestamp`<br>`TestLiveEighthCLI/range`<br>`TestLiveGUI/eighth/timestamps` |
| A8.19 | Високосный день до нашей эры читается в timestamp и timestamptz | `TestLiveEighthCLI/bc_leap`<br>`TestLiveGUI/eighth/timestamps` |
| A8.20 | Сортировка date и timestamp учитывает годы до нашей эры и после 9999 | `wall clock timestamps and dates sort extended years and BC numerically` |
| A8.21 | first-success предпочитает полный ответ усечённому, но сохраняет частичный при отсутствии полных | `TestEighthOptions/first_complete` |
| A8.22 | Пустой ключ сортировки и глобальная сортировка в per-shard не игнорируются | `TestEighthOptions/per_shard_order`<br>`TestEighthOptions/empty_sort_key` |
| A8.23 | validate и add не игнорируют лишние аргументы и следующие за ними флаги | `TestValidateDoesNotIgnoreArguments` |

## A9. CLI, Desktop и общая обработка результатов PostgreSQL

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A9.1 | При Ctrl+C на одном шарде прерывается чтение, а не сессия; следующий SELECT работает | `TestLiveNinthCLIInterrupt` |
| A9.2 | Ошибка в пути или лишний аргумент экспорта не перезаписывает существующий файл | `TestLiveNinthCLI/export` |
| A9.3 | COPY и чтение файла из Desktop не принимают незакрытые кавычки | `TestLiveNinthCLI/file_quotes`<br>`TestTokenizeArgs` |
| A9.4 | Лишние аргументы не запускают и не удаляют сохранённый запрос | `TestLiveNinthCLI/saved` |
| A9.5 | CLI читает, сохраняет и удаляет имена с пробелами и кавычками без изменения SQL; отсутствие имени не считается успешным удалением | `TestLiveNinthCLI/quoted_name` |
| A9.6 | Ошибка в аргументах timeout и maxrows не снимает ограничение | `TestLiveNinthCLI/limits` |
| A9.7 | Смена регистра не разрезает UTF-8 в дополнении команды и SQL | `TestNinthUnicodeCompletion` |
| A9.8 | После истечения таймаута не вызывается обработчик записи, stop-on-error останавливает очередь | `TestNinthExpiredShard` |
| A9.9 | Отменённое чтение с нескольких шардов не создаёт соединений и возвращает ошибку отмены | `TestNinthCancelledFanout` |
| A9.10 | Типы в схеме экспорта учитывают поля и точность interval, длину элементов массива и знаковый масштаб numeric (PG15+, проверка кодировки typmod) | `TestLiveNinthCLI/modifiers`<br>`TestTypeNameBuiltins` |
| A9.11 | Битовые строки, включая массивы и ведущие нули, не превращаются в числа или структуры pgx | `TestLiveNinthCLI/bits`<br>`TestLiveGUI/ninth/ranges` |
| A9.12 | Пустые, открытые и числовые диапазоны передаются как литералы PostgreSQL | `TestLiveNinthCLI/ranges`<br>`TestLiveGUI/ninth/ranges` |
| A9.13 | Массив daterange с годом 10000 не прерывает чтение | `TestLiveNinthCLI/extended_date`<br>`TestLiveGUI/ninth/date_range` |
| A9.14 | Мультидиапазоны и их массивы не раскрывают внутреннее представление драйвера (PG14+) | `TestLiveNinthCLI/multiranges` |
| A9.15 | Одинаковые tstzmultirange в разных часовых поясах совпадают в Desktop и дают кворум CLI (PG14+) | `TestLiveGUI/fifth/time_zones_and_arrays/multirange` |
| A9.16 | Нестандартные DateStyle и IntervalStyle не ломают чтение скаляров и массивов | `TestLiveNinthCLI/date_style`<br>`TestLiveNinthCLI/interval_style` |
| A9.17 | В режиме bytea_output=escape байты и массивы сохраняют нулевой байт, обратный слеш и значения выше 127 | `TestLiveNinthCLI/bytea_escape` |
| A9.18 | Отмена ввода параметров и повторный запуск занятой вкладки не сбрасывают набор результатов | `cancelled binding and ignored starts keep all previous result tabs` |
| A9.19 | Пока параметры запрашиваются, второй запрос и пакет не стартуют в той же вкладке | `pending parameter lookup cannot start a second batch on the same tab` |
| A9.20 | После смены подключения не открывается диалог параметров предыдущего запроса | `parameter lookup cannot prompt in a newly selected storage` |
| A9.21 | Отмена, смена цели или двойное нажатие не открывают лишнюю вкладку сохранённого SQL | `saved SQL never opens after dismissal or under a different target` |
| A9.22 | Сортировка, фильтр и увеличение лимита не подменяют SQL выполняющегося запроса | `table controls cannot replace the SQL of a running request` |
| A9.23 | Watch не превращает ноль и переполнение таймера в частые запросы | `watch rejects intervals that would overflow the native timer` |
| A9.24 | Миграция из нескольких SELECT проходит проверку всего файла, собственные транзакции отклоняются до подтверждения | `TestLiveGUI/ninth/script`<br>`migration accepts multiple reads using its own confirmed stage`<br>`a migration stage keeps its tab target and options when another tab is opened meanwhile` |
| A9.25 | Поздний ответ предпросмотра не скрывает результат применения или более свежий план | `late dry run cannot hide a completed migration`<br>`only the most recent migration preview can set a warning or clear the spinner` |
| A9.26 | Изменение SQL сбрасывает видимый план предыдущей миграции | `editing migration SQL invalidates a visible dry run` |
| A9.27 | Расчёт этапов независим для каждой вкладки и использует то же имя по умолчанию, что и применение | `stage refresh is independent per tab and uses the same default name as apply` |
| A9.28 | Статусы записи не сравниваются как содержимое таблиц на разных шардах | `TestLiveGUI/ninth/write_status`<br>`write status rows are not compared as shard data` |
| A9.29 | Сравнение больших DDL ограничивает размер матрицы и сохраняет строки обеих версий | `large DDL diff bounds the matrix and preserves both originals` |
| A9.30 | Отрицательная позиция курсора не приводит к панике в терминале и через API Desktop | `TestNinthCompletionCursor/terminal`<br>`TestNinthCompletionCursor/desktop` |
| A9.31 | Tab не вставляет старое дополнение после правки команды, смены цели, переноса курсора или Escape | `command completion discards stale hints on input, cursor change, escape or retarget` |

## A10. Нативный интерфейс, CLI и непокрытые ветки

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A10.1 | Кнопка и ⌘B скрывают дерево без пустой области справа. При восстановлении редактор занимает всю ширину | `collapsing connections leaves only the rail and a full width workspace after restore` |
| A10.2 | Предупреждения и путь к файлу видны в настройках, ошибки остаются над редактором. Для файла без паролей нет ложного утверждения об их наличии | `configuration warnings and paths live in settings, not above or below the editor`<br>`TestTenthConfigWithoutPasswords` |
| A10.3 | Watch один раз подставляет параметры выделенного запроса и повторяет именно его | `Watch binds the selection once and reuses it on every tick` |
| A10.4 | План строится с параметрами. ANALYZE после подтверждения использует уже показанный SQL | `EXPLAIN binds parameters before planning and reuses the shown SQL for ANALYZE`<br>`TestLiveTenthDesktop/plan` |
| A10.5 | Отмена ввода параметров или смена цели не запускают Watch и EXPLAIN | `cancelled or stale parameters start neither Watch nor EXPLAIN` |
| A10.6 | Автозаголовок следует за SQL без подставленных значений, ручное имя сохраняется после перезапуска | `automatic tab titles follow the editor, never bound values or a manual rename`<br>`workspace keeps automatic and manually renamed console titles distinct` |
| A10.7 | Быстрый поиск и подсчёт принимают числовой ID из подсказки, не угадывают составной ключ | `TestLiveTenthDesktop/quickID`<br>`TestLiveTenthCLI/pkey` |
| A10.8 | Колонка INCLUDE не считается частью первичного ключа | `TestLiveTenthCLI/pkey` |
| A10.9 | В подсказках и командах поиска поддерживаются пробелы, кавычки и табуляция. Значимые пробелы в строках сохраняются | `quick search suggests SQL identifiers with spaces and embedded quotes`<br>`TestLiveTenthCLI/quoted` |
| A10.10 | Ошибки шардов, GROUP BY и LIMIT не превращаются в ложный итог или результат поиска | `TestLiveTenthCLI/count`<br>`TestLiveTenthDesktop/tools` |
| A10.11 | Снимок нагрузки не перезаписывается с лишними аргументами. Неизвестные опции, нулевой лимит и флаг вместо значения дают ошибку | `TestLiveTenthCLI/workloadArgs`<br>`TestLiveTenthDesktop/tools` |
| A10.12 | В режиме --skew учитывается лимит и выявляется недоступный шард | `TestLiveTenthSkew` |
| A10.13 | Сохранение плана выполняется на явно указанном шарде и фиксирует его в метаданных | `TestLiveTenthCLI/shard` |
| A10.14 | Конфликтующие селекторы, неоднозначное сохранение и ANALYZE с --generic-plan отклоняются до выполнения | `TestLiveTenthCLI/flags` |
| A10.15 | EXPLAIN читает пути с пробелами и отклоняет лишние аргументы. CLI создаёт файлы эталона с правами 0600 | `TestLiveTenthCLI/files` |
| A10.16 | Оба варианта -f и --file недоступны в консоли Desktop для команд чтения | `TestTenthPlanFiles/fileAlias`<br>`TestValidateGUIReadOnlyCommandGuardsSideEffects` |
| A10.17 | При полном отказе EXPLAIN возвращает причину PostgreSQL и имя шарда | `TestLiveTenthCLI/errors` |
| A10.18 | Оценочный план соблюдает statement_timeout даже при выполнении функции на этапе планирования | `TestLiveTenthCLI/timeout` |
| A10.19 | Ctrl-C прерывает одношардовый EXPLAIN ANALYZE, не завершая CLI | `TestLiveTenthExplainInterrupt` |
| A10.20 | Пустой или неоднозначный корень JSON не принимается за план | `TestTenthPlanFiles/shape` |
| A10.21 | Desktop не сохраняет пустые и многооператорные запросы и не сравнивает эталон без SQL | `TestTenthPlanFiles/query`<br>`TestTenthPlanFiles/missingSQL` |
| A10.22 | При сбое записи метаданных не остаётся новый план со старым SQL и не теряется предыдущий запрос | `TestLiveTenthCLI/partial`<br>`TestTenthPlanFiles/partial` |
| A10.23 | Без разрешения нельзя перезаписать оставшийся SQL. При конкурентном создании эталона успешно только одно сохранение | `TestTenthPlanFiles/orphan`<br>`TestTenthPlanFiles/concurrent` |
| A10.24 | Список не содержит повреждённых планов и распознаёт ANALYZE старых эталонов без .env | `TestTenthPlanFiles/legacy` |
| A10.25 | Доступны эталоны за пределами первых двадцати. Поздний результат сравнения не попадает в другую группу | `baseline menu includes older plans and discards a late comparison for another group` |
| A10.26 | Нативный API сохраняет и удаляет запрос после перечитывания конфигурации | `TestLiveTenthDesktop/reload` |

## A11. Диагностика, каталог и просмотр данных

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A11.1 | Активность на общем сервере не дублируется по базам. Литералы видны только с --raw | `TestLiveEleventhCLI/activity` |
| A11.2 | Маскирование дробей, экспонент, разделителей и оснований без изменения имён | `TestEleventhMask` |
| A11.3 | Долгие транзакции: выбор базы и порог 50 мс | `TestLiveEleventhCLI/longtx` |
| A11.4 | Реальное ожидание advisory lock: блокировки и ожидающий PID только на своём шарде | `TestLiveEleventhCLI/locks` |
| A11.5 | Отказ cancel и terminate для PID из другой базы. Свой PID тестового клиента можно отменить. Запись в XDG без переноса строк | `TestLiveEleventhCLI/signal` |
| A11.6 | Ошибочные аргументы диагностики и описания таблицы не игнорируются | `TestLiveEleventhCLI/invalid` |
| A11.7 | Недоступная база: диагностика возвращает ошибку с именем шарда | `TestLiveEleventhCLI/partial` |
| A11.8 | Размеры пользовательских таблиц и доступность трёх шардов | `TestLiveEleventhCLI/sizes` |
| A11.9 | Имена с пробелами и удвоенными кавычками в `\d` и `\diff` | `TestLiveEleventhCLI/names` |
| A11.10 | Отличие отсутствующей таблицы от таблицы без колонок в описании и сравнении | `TestLiveEleventhCLI/zero` |
| A11.11 | Редактор терминала: кириллица, переносы, удаление слова и принятие подсказки | `TestEleventhEditor` |
| A11.12 | Desktop: дерево без индексов и последовательностей, колонки, DDL, внешние ключи | `TestLiveEleventhDesktop/catalog` |
| A11.13 | Desktop: состояние шардов, автодополнение, диагностика, история и команды | `TestLiveEleventhDesktop/commands` |
| A11.14 | Desktop: настройки сессии, режим записи, отсутствующий запуск и пустые запросы | `TestLiveEleventhDesktop/settings` |
| A11.15 | Desktop: этапы и предпросмотр миграции, оценка изменения данных | `TestLiveEleventhDesktop/migration` |
| A11.16 | Ещё 100 и сортировка учитывают введённый фильтр без Enter | `table paging and sorting use the visible WHERE instead of the previous filter` |
| A11.17 | Как SQL сохраняет фильтр и не меняет занятую вкладку | `table conversion retains pending input and cannot replace a busy view` |
| A11.18 | Второй оператор в фильтре не запускается, предыдущий результат не выдаётся за новый | `table rejects a second statement on paging and keeps the previous query provenance` |
| A11.19 | Ошибка всех шардов видна сразу, частичный ответ сохраняет строки | `all shard errors are visible without switching panels; partial results keep their rows` |
| A11.20 | Поиск по загруженной колонке находит её таблицу и схему | `tree search finds a loaded column even if neither schema nor table matches` |
| A11.21 | Вставка из дерева открывает консоль, если вкладок нет или открыты данные | `insert from the structure opens a console when a table or empty workspace is active` |
| A11.22 | Запоздавший DDL не перекрывает актуальный ответ; пустой список обработан | `late DDL responses cannot replace a newer request or show undefined on an empty result` |
| A11.23 | Сменили цель: старое дерево не показывается при загрузке и ошибке | `old tree cannot reappear while a new selector is warming or after catalog failure` |
| A11.24 | В отчёте doctor видна только своя зависшая транзакция, недоступные шарды не считаются успешно проверенными | `TestLiveEleventhCLI/doctor`<br>`TestLiveEleventhCLI/partial` |
| A11.25 | Снимки нагрузки: статистика своей базы, явный --db, сохранность снимка и ошибка неполного сравнения | `TestLiveEleventhWorkload` |
| A11.26 | В Desktop частичный ответ сохраняет блоки с предупреждением. Полный отказ остаётся ошибкой | `TestLiveEleventhPartialDesktop` |
| A11.27 | В таблице сессий PID клиента встречается ровно на своём шарде | `TestLiveGUI/tools_return_tables_as_data`<br>`row actions on a real activity table target the shard of the row, and only on its own cluster` |
| A11.28 | Обновление по таймеру не перезаписывает снимок нагрузки | `auto refresh is offered only for light diagnostics, never for doctor or find` |
| A11.29 | Запоздалый результат или ошибка автообновления не меняют новое состояние | `late tool refresh cannot overwrite the next result or disable its timer` |
| A11.30 | Поиск таблицы не скрывает её колонки, при пустом результате видна подсказка | `tree search by table keeps its columns and shows a message on no matches` |
| A11.31 | Вкладка без выбранных шардов не показывает дерево предыдущей | `switching to an unselected tab clears the previous catalog immediately` |
| A11.32 | После смены раздела запоздалый find не меняет выбранный шард | `previous tool group cannot redirect find after changing sections` |
| A11.33 | Заголовок инструмента указывает исходную цель, а не текущее подключение | `tool results identify the actual request instead of the newly selected target` |

## A12. Консоль, миграции, библиотека и форматирование SQL

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A12.1 | CLI: неверные аргументы команд истории, выхода, автодополнения и расширенного режима не меняют состояние сессии | `TestTwelfthHistory` |
| A12.2 | CLI: ошибка очистки файла истории не отображается как успех | `TestTwelfthHistory` |
| A12.3 | CLI: ширина приглашения продолжения для кириллицы и широких символов | `TestTwelfthPrompt` |
| A12.4 | Readline: многострочный запрос и отключение истории в сессии с PostgreSQL | `TestLiveTwelfthReadline` |
| A12.5 | План: частичный ответ нескольких шардов отличается от полного сбоя | `TestLiveTwelfthPlans/partial` |
| A12.6 | План: --shard не выходит за пределы выбора при ANALYZE и сохранении | `TestLiveTwelfthPlans/selected` |
| A12.7 | План: неверные флаги, версия PostgreSQL и зависимости опций | `TestLiveTwelfthPlans/options` |
| A12.8 | Консоль GUI: слово analyze внутри строки или комментария не включает ANALYZE | `TestLiveTwelfthPlans/gui` |
| A12.9 | План: выполнение по всем шардам, сохранение, чтение из файла, сравнение | `TestLiveTwelfthPlans/save` |
| A12.10 | Миграция: проверка индекса после переименования таблицы и ограничения | `TestLiveTwelfthDatabase/rename` |
| A12.11 | Миграция: переименование одноимённой временной таблицы не меняет цель проверки | `TestLiveTwelfthDatabase/same-name` |
| A12.12 | Миграция: несовпадение уникальности откатывает предшествующую запись | `TestLiveTwelfthDatabase/rollback` |
| A12.13 | Скрипт: частичное применение CONCURRENTLY и изоляция настроек файла | `TestLiveTwelfthDatabase/script` |
| A12.14 | COPY: откат при ошибке, повторная загрузка и прерывание потокового чтения | `TestLiveTwelfthDatabase/copy` |
| A12.15 | Desktop: ⌘S учитывает фильтр таблицы до нажатия Enter | `save dialog uses the visible table filter even before running the query` |
| A12.16 | Desktop: строки без столбцов отличаются от команды без результата | `zero-column query rows are not reported as a command without a result` |
| A12.17 | Библиотека: сбой загрузки не показывает историю другого сервиса | `failed library refresh cannot expose the previous service history` |
| A12.18 | Библиотека: ошибка открытия запроса не исчезает при перерисовке | `saved query errors stay visible without starting another library load` |
| A12.19 | Формат: табуляция, вложенные выражения и BETWEEN | `SQL style uses tabs and keeps function arguments and array elements inline` |
| A12.20 | Формат: короткие и длинные INSERT, VALUES, ON CONFLICT и SET | `SQL style formats short inserts and long conflict updates without alignment padding` |
| A12.21 | Формат: CTE, блокировки, вложенные запросы и RETURNING | `SQL style keeps CTE names and separates locking from update statements` |
| A12.22 | Формат: строки, комментарии, параметры, массивы, несколько запросов и повторное применение | `formatter preserves quoted bodies, comments, array bounds and independent statement scopes` |
| A12.23 | Формат: границы выделения не разрывают токены и не склеивают слова | `format ranges keep token boundaries including comments and dollar strings` |
| A12.24 | Формат: выделение сохраняет направление, соседние запросы не меняются | `formatting a selection keeps its direction and does not change adjacent statements` |
| A12.25 | Desktop: ⌥⇧F с печатным символом в macOS вызывает форматирование | `format shortcut uses the physical F key when macOS Option produces a symbol` |
| A12.26 | CLI: статический lint использует готовый снимок, не подключаясь к БД за новым | `TestLiveTwelfthDiagnostics/offline-lint` |
| A12.27 | CLI: предварительный план этапов, проверка задержки и сканирование индексов | `TestLiveTwelfthDiagnostics/preview` |
| A12.28 | CLI: справка и переключение раскладки в readline | `TestLiveTwelfthDiagnostics/settings` |
| A12.29 | Desktop: после отключения остаются подсказки команд, но не метки прежних шардов | `TestLiveTwelfthDesktop/disconnect` |
| A12.30 | Desktop: проверка параметров, подтверждение и добавление тестового подключения | `TestLiveTwelfthDesktop/registration` |
| A12.31 | Desktop: отказ при пустой миграции и неизвестном формате экспорта | `TestLiveTwelfthDesktop/invalid` |

## A13. Покрытие кода CLI и Desktop

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A13.1 | CLI: режимы проверки YAML, JSON и ошибки флагов | `TestCoverageCLIValidation`<br>`TestCoverageMainHelp` |
| A13.2 | CLI: SQL из stdin, план и предпросмотр без применения на трёх шардах | `TestLiveCoverageCLI` |
| A13.3 | Поиск конфига и приоритет путей | `TestCoverageConfigResolution` |
| A13.4 | Предупреждения, границы таймаутов и конфликт сохранения YAML | `TestCoverageConfigGuards` |
| A13.5 | Последовательное выполнение при пробелах и смешанном регистре режима | `TestCoverageSequentialMode` |
| A13.6 | Диапазоны хостов, ширина индекса и переполнение числа шардов | `TestCoverageHostRanges` |
| A13.7 | Мастер регистрации: подтверждение, отмена, неверные значения | `TestCoverageWizard`<br>`TestCoverageWizardValidators` |
| A13.8 | Меню консоли, смена цели, таймаута и редактора | `TestCoverageTerminalMenus`<br>`TestCoverageTerminalHelpers` |
| A13.9 | Клавиши редактора и вывод диагностических подсказок | `TestCoverageTerminalEditing`<br>`TestCoverageTerminalDiagnosis` |
| A13.10 | Tea без фонового readline, запуск и закрытие классического редактора | `TestCoverageTeaProgram`<br>`TestCoverageReadlineLifecycle`<br>`TestLiveTwelfthReadline` |
| A13.11 | Мета-команды, сохранённый набор, повтор на шарде и внешний редактор | `TestLiveCoverageCommands` |
| A13.12 | Дефисы в дополнении флагов и параметры EXPLAIN | `TestCoverageCommandFlagSuffixes` |
| A13.13 | Системные объекты, кавычки, квалифицированные имена и позиции ошибок | `TestCoverageCatalogCommands`<br>`TestCoverageRelationSpans`<br>`TestLiveCoverageCatalog` |
| A13.14 | Продолжение SQL, столбцы и псевдонимы подзапросов | `TestCoverageSQLContexts` |
| A13.15 | Литералы Unicode, границы SQL и запрет нескольких YAML-документов | `TestCoverageUnicodeLiteral`<br>`TestCoverageTermination`<br>`TestCoverageSingleDocument` |
| A13.16 | Диагностика, пороги блокировок и WAL, неполные данные | `TestCoverageDoctorOutput`<br>`TestCoverageDoctorThresholds` |
| A13.17 | Команды Desktop с подтверждением, COPY и недоступная оценка записи | `TestLiveCoverageGuarded` |
| A13.18 | Отказ до старта записи для DROP DATABASE | `TestCoverageWriteBackstop` |
| A13.19 | Ошибки частичной фиксации, незавершённый BEGIN и процедуры | `TestLiveCoverageWriteOutcomes` |
| A13.20 | Прерывание потока, недопустимый таймаут и закрытый пул | `TestLiveCoverageStreamErrors` |
| A13.21 | Прогресс при лимите строк, отмена и разрыв вывода watch | `TestLiveCoverageFanout` |
| A13.22 | Режимы объединения и SQLSTATE ошибочного шарда | `TestLiveCoverageQueryModes`<br>`TestLiveCoveragePerShard` |
| A13.23 | Массивы PostgreSQL, NULL, числа и некорректные данные протокола | `TestLiveCoverageCodecs`<br>`TestCoverageBadWireValues` |
| A13.24 | Признаки проблем в дереве плана и рекомендации | `TestCoverageAnalyzedTree`<br>`TestCoverageExplainDetails`<br>`TestCoverageAdvisorSQL` |
| A13.25 | Планы по шардам, сравнение и хранение на диске | `TestLiveCoveragePlans`<br>`TestCoverageOfflineExplain` |
| A13.26 | Восстановление невалидного индекса в отдельной БД | `TestLiveCoverageHeal` |
| A13.27 | Предпросмотр миграций, контрольная сумма и запрет смешанного файла | `TestCoverageMigrationFile`<br>`TestCoveragePlanBody` |
| A13.28 | Сохранённые наборы, запросы и конкуренция за блокировку | `TestCoverageSavedState`<br>`TestCoverageLockContention` |
| A13.29 | Повреждённые файлы учёта и параллельное редактирование запросов | `TestCoverageLedgerRecovery` |
| A13.30 | Переназначение меток шардов между этапами миграции | `TestCoverageStageRebinding` |
| A13.31 | Потоковый экспорт, структура JSON и ошибки записи | `TestCoverageEnvelopes`<br>`TestCoverageCreateStream`<br>`TestCoverageJSONStream` |
| A13.32 | Табличный вывод, схема, формат значений, лимиты и ошибки вывода | `TestCoverageTableSink`<br>`TestCoverageSchema`<br>`TestCoverageDisplayValues`<br>`TestCoverageRenderLimits`<br>`TestCoverageOutputFailure` |
| A13.33 | Desktop: закрытие, запрет повторного открытия и изменения настроек | `TestCoverageDesktopShutdown`<br>`TestCoverageSettingsAndLifecycle` |
| A13.34 | Desktop: параметры диалогов, отмена, экспорт и экранирование уведомлений | `TestCoverageNativeDialogs`<br>`TestCoverageNotificationText` |
| A13.35 | Desktop: ошибки операций, частичные результаты и сеансы после перезагрузки | `TestCoverageInvalidOperations`<br>`TestCoveragePartialProgress`<br>`TestLiveCoverageDesktopSessions` |
| A13.36 | DDL временных и нежурналируемых таблиц, представлений и секций | `TestCoverageDDLVariants` |

## A14. Выбор шардов и проверка остатка покрытия

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A14.1 | Скрытые фильтром шарды не меняются при групповом выборе и Shift | `filtered shard actions leave hidden positions unchanged` |
| A14.2 | Окно выбора наследует фильтр и применяет изменения только после подтверждения | `expanded shard picker retains the filter and applies the draft only on confirmation` |
| A14.3 | Номер, точное имя и all в фильтре совпадают с выбором по Enter | `selector preview matches Enter for a single number, exact name and all` |
| A14.4 | Высота панели сохраняется после перетаскивания, меняется стрелками и сбрасывается | `shard panel resize leaves both trees accessible`<br>`shard separator saves drag and keyboard size and supports reset` |
| A14.5 | Собственная стоимость узлов EXPLAIN согласована в CLI и Desktop | `TestFourteenthPlanCost`<br>`TestLiveFourteenthExplain`<br>`small estimated node cost and Russian row count remain readable` |
| A14.6 | Точки и разделители в именах объектов не склеивают разные планы | `TestFourteenthPlanIdentifiers` |
| A14.7 | Отмена до запуска миграции не сбрасывает успешные шарды | `TestLiveFourteenthMigrationCancel` |
| A14.8 | Занятый слот записи, отмена и прогресс записи по шардам | `TestLiveFourteenthWriteProgress` |
| A14.9 | Недоступный шард не выдаёт успешную загрузку каталога | `TestLiveFourteenthCatalog` |
| A14.10 | Ошибки запросов к отсутствующему подключению Desktop | `TestFourteenthInvalidRequests` |
| A14.11 | Отказ от системных уведомлений исключает резервный вызов AppleScript | `TestFourteenthNotification`<br>`TestFourteenthNotificationFallbackUnavailable` |
| A14.12 | Подсказки без подключения, пустая цель после find и закрытая сессия | `TestFourteenthCommandSession` |
| A14.13 | Выбор сохранённого набора шардов в меню CLI и отмена | `TestFourteenthCustomShardSet` |
| A14.14 | Повторный поиск Ctrl-R и восстановление черновика без совпадений | `TestFourteenthHistorySearch` |
| A14.15 | Размер терминала и прокрутка редактора | `TestFourteenthTeaViewport` |
| A14.16 | Запуск REPL, прерывание и конец ввода | `TestFourteenthStartup` |
| A14.17 | Диагностика автодополнения, истории и отсутствия шардов | `TestFourteenthStatus` |
| A14.18 | Лишние аргументы compare, различия схем и ограничение длинного вывода | `TestFourteenthCompare` |
| A14.19 | Проверки до начала записи и недоступный журнал | `TestFourteenthWriteChecks` |
| A14.20 | Поиск, подсчёт и загрузка подсказок в PostgreSQL | `TestLiveFourteenthConnections` |
| A14.21 | Ошибка COPY не уничтожает старый файл, подтверждённая замена работает | `TestLiveFourteenthCopy` |
| A14.22 | SQL NULL из драйвера отличается от пустого текста в CSV и JSON | `TestFourteenthExportValues` |
| A14.23 | Сбои записи CSV и JSON, некорректный JSON | `TestFourteenthStreamFailures` |
| A14.24 | Откат комплекта файлов плана при сбое каждого из шести перемещений | `TestFourteenthBaselineRollback` |
| A14.25 | Коды возврата CLI при справке, ошибке и частичном результате | `TestFourteenthCLIExit` |
| A14.26 | Проверка после add: strict, разрешённые предупреждения, отмена | `TestFourteenthAddConfig` |
| A14.27 | Недоступные пути истории и конфигурации, ошибка блокировки | `TestFourteenthLocalFiles`<br>`TestFourteenthConfigFailures` |
| A14.28 | Запись новой версии миграции не наследует старую контрольную сумму шарда | `TestFourteenthLedger` |
| A14.29 | Повреждённый журнал не перезаписывается и не удерживает блокировку | `TestFourteenthLedgerRecovery` |
| A14.30 | Переименование индексов и проверка результата DDL | `TestFourteenthIndexRename`<br>`TestFourteenthIndexPostconditions` |
| A14.31 | Скрытие пароля в ошибке подключения и прогресс отменённого запроса | `TestFourteenthPoolErrors` |
| A14.32 | Подсказки за границами текста, повторные таблицы, CTE и подзапросы | `TestFourteenthCompletion` |
| A14.33 | Порядок таблиц, представлений, последовательностей и функций | `TestFourteenthObjectOrder` |
| A14.34 | Desktop COPY TO: yes не заменяет force и подтверждение overwrite | `TestLiveFourteenthGuardedCopy`<br>`TestFourteenthPrompts` |
| A14.35 | Фильтры нагрузки, стабильная сортировка и обнаружение сброса счётчиков до нуля | `TestFourteenthWorkload` |
| A14.36 | Кворум сравнивает нулевые значения и различает типы колонок | `TestFourteenthQuorumTypes` |
| A14.37 | Неполная проверка индексов, недоступная БД, возобновление и повторное применение миграции | `TestFourteenthOfflineGuards` |

## A15. Нагрузка, отмена и повтор миграций

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A15.1 | Лимит соединений при 128 профилях на одном адресе и двух последовательных веерных запросах | `TestLiveGUI/shared_endpoint` |
| A15.2 | Ожидание свободного слота учитывает таймаут и не задерживает другой адрес | `TestEndpointWaitCancellation` |
| A15.3 | Откат сбойного шарда и двукратное возобновление после перезапуска без повторной записи | `TestLiveGUI/migration_failures/resume` |
| A15.4 | Обрыв после UPDATE до COMMIT блокирует автоматический повтор миграции | `TestLiveGUI/migration_failures/disconnect` |
| A15.5 | Отмена активной миграции сохраняет первый шард, откатывает второй в тесте с pg_sleep и не запускает третий | `TestLiveGUI/migration_failures/cancel` |
| A15.6 | CLI различает ошибку PostgreSQL и не запущенный после остановки шард в таблице и JSON | `TestLiveRolloutNotStarted` |
| A15.7 | Перетаскивание разделителя без выделения текста и синхронизация высоты с VoiceOver | `shard separator saves drag and keyboard size and supports reset` |
| A15.8 | Счётчики успешных, отменённых и ошибочных шардов не смешиваются | `cancelled shards are separate from errors and never count as successful` |

## A16. Сохранение SQL при выходе из Desktop

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A16.1 | Backspace и немедленный выход без beforeunload: удалённый символ не возвращается, курсор и соседний запрос сохранены | `native close before debounce does not restore a deleted SQL suffix` |
| A16.2 | Последняя вставка сохраняется дословно, в том числе `;j` в комментарии. Пароли в черновик не попадают | `immediate SQL drafts keep literal j and still exclude credentials` |
| A16.3 | Автораскладка преобразует `о` в `j` при вводе, но не при чтении вкладок | `keyboard layout correction applies to typed Cyrillic but not restored SQL` |
| A16.4 | После закрытия последней вкладки и немедленного выхода старый SQL не открывается снова | `closing the last query tab survives immediate native quit` |

## A17. Разбор SQL, цель, выполнение и восстановление Desktop

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A17.1 | Закрытие последней вкладки до отложенного сохранения сохраняет курсор для запуска нужного выражения | `closing the final editor captures its latest cursor before the debounce` |
| A17.2 | Таймаут учитывает округление PostgreSQL, ненулевые минуты не должны отключать ограничение | `TestPostgresTimeoutUnits` |
| A17.3 | Продолжение E-строки после переноса сохраняет экранирование при разборе, форматировании и выполнении | `TestContinuedPostgresEscapeLiteral`<br>`continued E literals preserve quotes semicolons and parameter text`<br>`TestLiveGUI/continued_escape_literal` |
| A17.4 | При правке во время подстановки параметров или выполнения пакета результат привязан к отправленному SQL | `pending parameter and batch results retain the document that was submitted` |
| A17.5 | Если часть шардов исчезла, выбор сброшен целиком. Подсказка исчезает после повторного выбора | `reload clears the full selection if any requested position has disappeared` |
| A17.6 | После ошибки при старте исправленный конфиг и черновики загружаются без перезапуска | `TestReloadAfterInvalidStartupConfig`<br>`reload after invalid startup restores drafts without selecting a target` |
| A17.7 | Новая консоль из дерева подключений не наследует фильтр закрытой вкладки | `an empty console opened via storage never inherits closed result filters` |
| A17.8 | Сортировка интервалов PostgreSQL учитывает дни, месяцы и микросекунды | `TestMergedIntervalPostgresOrder`<br>`interval columns sort by PostgreSQL duration not display text` |
| A17.9 | Имена сервиса и хранилища можно использовать в адресе цели | `TestTargetNamesRoundTrip` |
| A17.10 | Отмена запроса не увеличивает счётчик ошибок в прогрессе | `TestLiveGUI/cancel_running_query`<br>`TestLiveFourteenthWriteProgress` |
| A17.11 | Автоматический заголовок сохраняется до следующей правки | `a generated title is persisted after execution without another edit` |
| A17.12 | Восстановленный SQL не перехватывает ввод. Автораскладка меняет о и я только при вводе | `restored SQL does not take focus from other controls`<br>`keyboard layout correction applies to typed Cyrillic but not restored SQL` |

## A18. Переносы в SQL и отрисовка CLI

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A18.1 | Каждая колонка SELECT начинается с новой строки, включая короткие списки и DISTINCT ON | `SELECT puts every column on a new line even for short lists and modifiers` |
| A18.2 | Редактор CLI получает дескриптор для определения ширины терминала, а ошибки записи доходят до REPL | `TestEditorOutputPreservesTerminalAndTracksErrors` |

## A19. Отображение номера шарда

| ID | Проверяемый сценарий | Тесты |
|---|---|---|
| A19.1 | CLI и Desktop показывают один номер вместо 0..0. При совпадении номера с именем другого шарда выбор по позиции сохраняется | `TestShardMenuDisplaysOnePosition`<br>`TestDisplaySelector`<br>`single shard labels hide the range without changing the execution selector`<br>`only single-position ranges are shortened for display` |
| A19.2 | После поиска подсказка \s показывает один номер, кроме случая, когда он совпадает с именем другого шарда | `TestLiveSixthAuditCLI/find_copyable_shard_numbers` |
