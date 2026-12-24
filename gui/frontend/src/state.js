// Terox Desktop — state. Generated from the former single main.js; see README.

const state = {
  boot: null,
  service: '',
  storage: '',
  selector: 'all',
  page: 'query',
  toolGroup: 'objects',
  operations: new Map(),
  leases: new Set(),          // storages with an enabled write lease in the core
  health: null,               // { key, selector, byLabel, at }
  shardSets: { key: '', list: [] },
  toolRefresh: { seconds: 0, timer: null, busy: false },
  lastTool: null,
  quick: { table: localStorage.getItem('terox.quick.table') || '', where: '' },
  response: null,
  error: '',
  shards: [],
  catalog: null,
  catalogRequest: 0,
  treeRequest: 0,
  expandedServices: new Set(),
  expandedStorages: new Set(),
  selectedPositions: new Set(),
  writeMode: false,
  toolResult: '',
  toolError: '',
  tabs: [],
  closedTabs: [],
  activeTabId: 0,
  nextTabId: 1,
  databaseTree: null,
  savedQueries: [],
  history: [],
  libraryError: '',
  savedQueryFilter: '',
  historyFilter: '',
  libraryLoadSequence: 0,
  resultFilter: '',
  resultPanel: 'rows',
  resultFilterInvert: false,
  watchTimer: null,
  watchTabId: 0,
  watchInterval: 2000,
  commandResult: '',
  commandError: '',
  maintenanceResult: '',
  maintenanceError: '',
  maintenanceAction: 'copy',
  maintenanceBusy: false,
  formDrafts: {},
  expandedSchemas: new Set(),
  expandedRelations: new Set(),
  theme: localStorage.getItem('terox.theme') === 'light' ? 'light' : 'dark',
}

const toolGroups = {
  objects: [
    ['dt', 'Таблицы', 'Список пользовательских таблиц и оценки строк', '', ''],
    ['dn', 'Схемы', 'Пользовательские схемы без системных', '', ''],
    ['di', 'Индексы', 'Индексы, таблицы и размеры', '', ''],
    ['d', 'Описание таблицы', 'Колонки, индексы, ключи, constraints и размер', 'schema.table', ''],
    ['diff', 'Дрейф схемы', 'Сравнить структуру таблицы на выбранных шардах', 'schema.table', ''],
  ],
  data: [
    ['find', 'Найти объект', 'Пробежаться по шардам и переключиться на найденный', 'items.items item_id=123', ''],
    ['count', 'Посчитать', 'Количество строк по шардам и общий итог', 'items.items status = 1', ''],
    ['sizes', 'Размеры таблиц', 'Крупнейшие таблицы и доля мёртвых строк', '20', '20'],
  ],
  diagnostics: [
    ['ping', 'Доступность', 'Проверить соединение и задержку каждого шарда', '', ''],
    ['doctor', 'Doctor', 'Комплексная проверка подключений, блокировок, bloat и индексов', '', '--all'],
    ['activity', 'Активность', 'Активные backend-процессы, ожидания и возраст транзакций', '', ''],
    ['locks', 'Блокировки', 'Сводка lock type/mode/granted', '', ''],
    ['blockers', 'Кто блокирует', 'Заблокированные backend и их блокировщики', '', ''],
    ['longtx', 'Долгие транзакции', 'Транзакции старше выбранного порога', '30s', '1m'],
    ['statements', 'Нагрузка', 'Top запросов из pg_stat_statements', '20 --mean', '20'],
  ],
  plans: [
    ['explain', 'План запроса', 'EXPLAIN и поиск проблем в плане без выполнения запроса', 'select …', ''],
    ['advise', 'Индексный советник', 'Найти seq scan и предложить индекс с rollback', 'select …', ''],
    ['lint', 'SQL lint', 'Статические предупреждения до обращения к базе', 'select …', ''],
    ['compare', 'Сравнить storage', 'Схема, индексы, extensions и config относительно другого storage', 'service/storage', ''],
  ],
}

const app = document.querySelector('#app')

function selectedStorage() {
  const service = state.boot?.services?.find((item) => item.name === state.service)
  return service?.storages?.find((item) => item.name === state.storage)
}

function request(sql, confirmation = '') {
  return {
    service: state.service, storage: state.storage, selector: state.selector || 'all', sql,
    writeMode: state.writeMode, confirmation,
  }
}

function executionTarget() {
  return JSON.stringify([state.activeTabId, state.service, state.storage, state.selector, [...state.selectedPositions], state.configEpoch])
}

function activeTab() { return state.tabs.find((tab) => tab.id === state.activeTabId) }

// Every console tab runs its queries and migrations independently.
function operationOf(owner) { return state.operations.get(owner) || null }

// CodeMirror instances live here so every module can replace them.
const editors = { sql: null, sqlTab: null }

export { activeTab, app, editors, executionTarget, operationOf, request, selectedStorage, state, toolGroups }
