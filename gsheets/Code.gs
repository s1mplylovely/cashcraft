/** Триггер onOpen строит меню CashCraft */
function onOpen() {
  SpreadsheetApp.getUi()
    .createMenu('CashCraft')
    .addItem('Создать транзакцию (активная строка)', 'createTransactionFromRow')
    .addItem('Создать/перезаписать бюджет (активная строка)', 'createBudgetFromRow')
    .addSeparator()
    .addItem('Загрузить транзакции', 'loadTransactions')
    .addItem('Загрузить бюджеты', 'loadBudgets')
    .addItem('Загрузить отчет (текущий месяц)', 'loadReport')
    .addSeparator()
    .addItem('Регистрация пользователя', 'registerUser')
    .addToUi();
}

function props_() {
  return PropertiesService.getScriptProperties();
}

function apiBase_() {
  var base = props_().getProperty('API_BASE');
  if (!base) throw new Error('Задайте свойство скрипта API_BASE (адрес Gateway)');
  return base.replace(/\/+$/, '');
}

/** id текущего пользователя (сохраняется при регистрации), '' если не задан */
function userId_() {
  return props_().getProperty('USER_ID') || '';
}

/** Получить JWT (логин), с кешированием на ~50 минут */
function getToken_() {
  var cache = CacheService.getScriptCache();
  var cached = cache.get('jwt');
  if (cached) return cached;

  var email = props_().getProperty('AUTH_EMAIL');
  var password = props_().getProperty('AUTH_PASSWORD');
  var resp = UrlFetchApp.fetch(apiBase_() + '/auth/login', {
    method: 'post',
    contentType: 'application/json',
    headers: baseHeaders_(),
    muteHttpExceptions: true,
    payload: JSON.stringify({ email: email, password: password }),
  });
  if (resp.getResponseCode() !== 200) {
    throw new Error('Логин не удался: ' + resp.getContentText());
  }
  var token = JSON.parse(resp.getContentText()).token;
  cache.put('jwt', token, 3000);
  return token;
}

/** Базовые заголовки для всех запросов */
function baseHeaders_() {
  return { 'ngrok-skip-browser-warning': 'true' };
}

/**
 * Заголовки для защищенных эндпоинтов: Bearer-токен и id пользователя.
 * X-User-Id изолирует транзакции и бюджеты по пользователю на стороне Gateway/Ledger.
 */
function authHeaders_() {
  var headers = baseHeaders_();
  headers.Authorization = 'Bearer ' + getToken_();
  var uid = userId_();
  if (uid) headers['X-User-Id'] = uid;
  return headers;
}

/**
 * Регистрация пользователя из свойств AUTH_EMAIL / AUTH_PASSWORD.
 * Сохраняет id созданного пользователя в свойство USER_ID — он затем
 * отправляется с транзакциями и бюджетами (заголовок X-User-Id).
 */
function registerUser() {
  var email = props_().getProperty('AUTH_EMAIL');
  var password = props_().getProperty('AUTH_PASSWORD');
  var resp = UrlFetchApp.fetch(apiBase_() + '/auth/register', {
    method: 'post',
    contentType: 'application/json',
    headers: baseHeaders_(),
    muteHttpExceptions: true,
    payload: JSON.stringify({ email: email, password: password }),
  });

  var code = resp.getResponseCode();
  var body = resp.getContentText();
  if (code === 201) {
    var data = JSON.parse(body);
    if (data.id !== undefined && data.id !== null) {
      props_().setProperty('USER_ID', String(data.id));
    }
    // новый токен содержит актуальный id в subject — сбрасываем кеш логина
    CacheService.getScriptCache().remove('jwt');
    SpreadsheetApp.getUi().alert('Регистрация: OK, id пользователя = ' + data.id);
  } else {
    SpreadsheetApp.getUi().alert('Регистрация: ' + code + ' ' + body);
  }
}

/**
 * Создать транзакцию из активной строки листа «Транзакции»
 * Колонки: A=amount, B=category, C=description, D=date (YYYY-MM-DD)
 * Статус пишется в колонку E
 */
function createTransactionFromRow() {
  var sheet = SpreadsheetApp.getActive().getSheetByName('Транзакции');
  if (!sheet) throw new Error('Нет листа «Транзакции»');
  var row = sheet.getActiveCell().getRow();
  if (row < 2) throw new Error('Выберите строку с данными (не заголовок)');

  var values = sheet.getRange(row, 1, 1, 4).getValues()[0];
  var payload = {
    amount: Number(values[0]),
    category: String(values[1]),
    description: String(values[2]),
    date: formatDate_(values[3]),
  };

  var resp = UrlFetchApp.fetch(apiBase_() + '/api/transactions', {
    method: 'post',
    contentType: 'application/json',
    headers: authHeaders_(),
    muteHttpExceptions: true,
    payload: JSON.stringify(payload),
  });

  var code = resp.getResponseCode();
  var status = code === 201 ? 'OK #' + JSON.parse(resp.getContentText()).ID
                            : 'Ошибка ' + code + ': ' + resp.getContentText();
  sheet.getRange(row, 5).setValue(status);
}

/**
 * Создать/обновить бюджет из активной строки листа «Бюджеты».
 * Колонки: A=category, B=limit, C=period ('месяц' или 'год').
 * Статус пишется в колонку D.
 */
function createBudgetFromRow() {
  var sheet = SpreadsheetApp.getActive().getSheetByName('Бюджеты');
  if (!sheet) throw new Error('Нет листа «Бюджеты» (используйте «Загрузить бюджеты», чтобы создать его)');
  var active = sheet.getActiveCell();
  if (active.getSheet().getName() !== 'Бюджеты') {
    throw new Error('Перейдите на лист «Бюджеты» и выберите строку с данными');
  }
  var row = active.getRow();
  if (row < 2) throw new Error('Выберите строку с данными (не заголовок)');

  var values = sheet.getRange(row, 1, 1, 3).getValues()[0];
  var payload = {
    category: String(values[0]),
    limit: Number(values[1]),
    period: String(values[2]),
  };

  var resp = UrlFetchApp.fetch(apiBase_() + '/api/budgets', {
    method: 'post',
    contentType: 'application/json',
    headers: authHeaders_(),
    muteHttpExceptions: true,
    payload: JSON.stringify(payload),
  });

  var code = resp.getResponseCode();
  var status = code === 201 ? 'OK'
                            : 'Ошибка ' + code + ': ' + resp.getContentText();
  sheet.getRange(row, 4).setValue(status);
}

/** Загрузить транзакции текущего пользователя в лист «Транзакции» */
function loadTransactions() {
  var resp = UrlFetchApp.fetch(apiBase_() + '/api/transactions', {
    method: 'get',
    headers: authHeaders_(),
    muteHttpExceptions: true,
  });
  if (resp.getResponseCode() !== 200) {
    throw new Error('Транзакции не получены: ' + resp.getContentText());
  }
  var txs = JSON.parse(resp.getContentText()) || [];

  var sheet = transactionsSheet_();
  sheet.clearContents();
  sheet.getRange(1, 1, 1, 5).setValues([['Сумма', 'Категория', 'Описание', 'Дата', 'Статус']]);
  var rows = txs.map(function (t) {
    return [t.Amount, t.Category, t.Description, t.Date, '#' + t.ID + ' (сохранено)'];
  });
  if (rows.length) sheet.getRange(2, 1, rows.length, 5).setValues(rows);
  return rows.length;
}

/** Возвращает лист «Транзакции», создавая его с заголовком при отсутствии */
function transactionsSheet_() {
  var ss = SpreadsheetApp.getActive();
  var sheet = ss.getSheetByName('Транзакции');
  if (!sheet) {
    sheet = ss.insertSheet('Транзакции');
    sheet.getRange(1, 1, 1, 5).setValues([['Сумма', 'Категория', 'Описание', 'Дата', 'Статус']]);
  }
  return sheet;
}

/** Загрузить бюджеты текущего пользователя в лист «Бюджеты» */
function loadBudgets() {
  var resp = UrlFetchApp.fetch(apiBase_() + '/api/budgets', {
    method: 'get',
    headers: authHeaders_(),
    muteHttpExceptions: true,
  });
  if (resp.getResponseCode() !== 200) {
    throw new Error('Бюджеты не получены: ' + resp.getContentText());
  }
  var budgets = JSON.parse(resp.getContentText()) || [];

  var sheet = budgetsSheet_();
  sheet.clearContents();
  sheet.getRange(1, 1, 1, 4).setValues([['Категория', 'Лимит', 'Период', 'Статус']]);
  var rows = budgets.map(function (b) {
    return [b.Category, b.Limit, b.Period, ''];
  });
  if (rows.length) sheet.getRange(2, 1, rows.length, 4).setValues(rows);
  return rows.length;
}

/** Возвращает лист «Бюджеты», создавая его с заголовком при отсутствии */
function budgetsSheet_() {
  var ss = SpreadsheetApp.getActive();
  var sheet = ss.getSheetByName('Бюджеты');
  if (!sheet) {
    sheet = ss.insertSheet('Бюджеты');
    sheet.getRange(1, 1, 1, 4).setValues([['Категория', 'Лимит', 'Период', 'Статус']]);
  }
  return sheet;
}

/** Загрузить отчет за текущий месяц в лист «Отчет» */
function loadReport() {
  var now = new Date();
  var from = Utilities.formatDate(new Date(now.getFullYear(), now.getMonth(), 1), tz_(), 'yyyy-MM-dd');
  var to = Utilities.formatDate(now, tz_(), 'yyyy-MM-dd');

  var resp = UrlFetchApp.fetch(apiBase_() + '/api/reports/summary?from=' + from + '&to=' + to, {
    method: 'get',
    headers: authHeaders_(),
    muteHttpExceptions: true,
  });
  if (resp.getResponseCode() !== 200) {
    throw new Error('Отчет не получен: ' + resp.getContentText());
  }
  var report = JSON.parse(resp.getContentText());

  var ss = SpreadsheetApp.getActive();
  var sheet = ss.getSheetByName('Отчет') || ss.insertSheet('Отчет');
  sheet.clearContents();
  sheet.getRange(1, 1, 1, 4).setValues([['Категория', 'Потрачено', 'Лимит', '% бюджета']]);
  var rows = (report.categories || []).map(function (c) {
    return [c.category, c.spent, c.limit, c.percent];
  });
  if (rows.length) sheet.getRange(2, 1, rows.length, 4).setValues(rows);
  sheet.getRange(rows.length + 2, 1, 1, 2).setValues([['ИТОГО', report.total]]);
}

/** Часовой пояс таблицы (в нем хранятся даты ячеек) */
function tz_() {
  return SpreadsheetApp.getActive().getSpreadsheetTimeZone();
}

/** Приводит дату ячейки к строке YYYY-MM-DD */
function formatDate_(v) {
  if (v instanceof Date) return Utilities.formatDate(v, tz_(), 'yyyy-MM-dd');
  return String(v);
}
