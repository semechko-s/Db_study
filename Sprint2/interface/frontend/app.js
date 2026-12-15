const $ = (s) => document.querySelector(s);
const pages = {
  home: "Обзор",
  requests: "Заявки",
  queue: "Очередь",
  clients: "Клиенты",
  equipment: "Техника",
  staff: "Сотрудники",
  parts: "Запчасти",
  payments: "Оплаты",
  reports: "Отчёты",
  notifications: "Уведомления",
};
const paths = [
  "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
  "M5 4h14v17H5z M9 3h6v3H9z M9 11h6M9 16h4",
  "M4 6h16M4 12h11M4 18h6M18 15l3 3-3 3",
  "M3 21v-2a6 6 0 0112 0v2 M9 3a4 4 0 100 8 4 4 0 000-8 M16 4q6 3 0 7 M17 14q5 1 4 7",
  "M3 4h18v13H3z M12 17v4M8 21h8",
  "M3 7h18v13H3z M8 7V4h8v3 M3 12h18 M12 11v3",
  "M12 2l9 5v10l-9 5-9-5V7z M3 7l9 5 9-5M12 12v10M8 5l8 5",
  "M2 5h20v14H2z M2 10h20M6 15h4",
  "M3 3v18h18M8 16v-5M13 16V5M18 16V8",
  "M4 17h16l-2-4V9a6 6 0 00-12 0v4zM10 21h4",
  "M20 9a8 8 0 10-1 8M20 4v6h-6",
  "M4 12l5 5L20 6",
];
const icon = (i) =>
  `<svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="${paths[i]}"/></svg>`;
const states = [
  "Создана",
  "Принята",
  "На диагностике",
  "Ожидание",
  "В ремонте",
  "Готова",
  "Закрыта",
  "Отменена",
];
const colors = [
  "#345fed",
  "#04889c",
  "#8051d6",
  "#b66a05",
  "#2852be",
  "#078565",
  "#687891",
  "#cb4357",
];
const reasons = {
  CLIENT_APPROVAL: "Согласование с клиентом",
  PART_WAITING: "Ожидание деталей",
  ADDITIONAL_DIAGNOSTICS: "Дополнительная диагностика",
  OTHER: "Другое",
};
const esc = (v) =>
  String(v ?? "—")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
const rub = (n) => (n == null ? "—" : Number(n).toLocaleString("ru-RU") + " ₽");
const date = (s) => (s ? s.slice(0, 10).split("-").reverse().join(".") : "—");
const device = (r) => esc(r.manufacturer + " " + r.model);
const color = (i) => `--ink:${colors[i]};--tint:${colors[i]}14`;
const pill = (s) =>
  `<span class="pill" style="${color(states.indexOf(s))}">${esc(s)}</span>`;
const dialog = $("dialog");
let db,
  page,
  version = 0,
  days = 14,
  timer;
const year = new Date().getFullYear();
$("#date").textContent = new Date().toLocaleDateString("ru-RU", {
  weekday: "long",
  day: "numeric",
  month: "long",
  year: "numeric",
});
$("#refresh").innerHTML = icon(10);
function toast(s) {
  $("#toast").textContent = s;
  $("#toast").hidden = false;
  clearTimeout(timer);
  timer = setTimeout(() => ($("#toast").hidden = true), 3500);
}
async function api(path, body) {
  const res = await fetch(
    "/api/" + path,
    body
      ? {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        }
      : {},
  );
  const data = await res.json();
  if (res.status === 401 && path !== "login") signedOut();
  if (!res.ok) throw Error(data.error.details?.action || data.error.message);
  return data;
}
async function load() {
  if (!user) return;
  const n = ++version;
  page = allowedPages.includes(location.hash.slice(1))
    ? location.hash.slice(1)
    : "home";
  $("nav").innerHTML = Object.entries(pages)
    .map(([k, v], i) =>
      !allowedPages.includes(k)
        ? ""
        : `<a href="#${k}" class="${k === page ? "active" : ""}">${icon(i)}${k === "requests" && isTech() ? "Мои заявки" : v}</a>`,
    )
    .join("");
  $("h1").textContent =
    page === "requests" && isTech() ? "Мои заявки" : pages[page];
  $("#connection").textContent = "Загрузка…";
  try {
    const result = await api("center");
    if (n !== version) return;
    db = Object.fromEntries(
      Object.entries(result).map(([k, v]) => [k, v || []]),
    );
    $("#connection").textContent = "●  База подключена";
    render();
  } catch (e) {
    if (n !== version) return;
    db = null;
    $("#connection").textContent = "Нет подключения";
    $("#content").innerHTML =
      `<section>Не удалось загрузить данные. ${esc(e.message)} <button onclick="load()">Повторить</button></section>`;
  }
}
window.onhashchange = () => {
  dialog.close();
  load();
};
$("#refresh").onclick = load;
const button = (action, label, id = 0, cls = "", repair = 0) =>
  !can(action)
    ? ""
    : `<button class="${cls}" data-action="${action}" data-id="${id}" data-repair="${repair}">${label}</button>`;
function table(head, rows) {
  return rows.length
    ? `<div class="scroll"><table><thead><tr>${head
        .split("|")
        .map((v) => `<th>${v}</th>`)
        .join(
          "",
        )}</tr></thead><tbody>${rows.map(([id, ...cells]) => `<tr ${id ? 'data-id="' + id + '"' : ""}>${cells.map((v) => `<td>${v}</td>`).join("")}</tr>`).join("")}</tbody></table></div>`
    : '<div class="empty">Нет записей</div>';
}
function requests(rows) {
  return table(
    isTech()
      ? "Заявка|Неисправность|Техника|Статус|Мастер|Стоимость"
      : "Заявка|Клиент|Техника|Статус|Мастер|Стоимость",
    rows.map((r) => [
      r.id,
      button("view", "#" + r.id, r.id, "link") +
        "<small>" +
        date(r.created_at) +
        "</small>",
      isTech()
        ? esc(r.description.slice(0, 32))
        : esc(r.client) + "<small>" + esc(r.contact) + "</small>",
      device(r) + "<small>" + esc(r.type) + "</small>",
      pill(r.status),
      esc(r.master),
      rub(r.total_cost ?? r.preliminary_cost),
    ]),
  );
}
const panel = (title, body, controls = "") =>
  `<section><div class="row"><h2>${title}</h2>${controls}</div>${body}</section>`;
function graph() {
  const counts = {};
  for (const r of db.requests) {
    const d = r.created_at.slice(0, 10);
    counts[d] = (counts[d] || 0) + 1;
  }
  const entries = Array.from({ length: days }, (_, i) => {
    const d = new Date();
    d.setDate(d.getDate() + i - days + 1);
    const key = d.toLocaleDateString("sv-SE");
    return [date(key).slice(0, 5), counts[key] || 0];
  });
  const step = Math.max(
    1,
    Math.ceil(Math.max(...entries.map((d) => d[1])) / 4),
  );
  const x = (i) => 30 + (440 * i) / (days - 1),
    y = (v) => 170 - (37 * v) / step;
  const line = entries.map(([, v], i) => x(i) + "," + y(v)).join(" ");
  return `<svg class="chart" viewBox="0 0 500 205" role="img" aria-label="Количество заявок по дням" font-size="12" fill="#74819b">
 <defs><linearGradient id="fill" x2="0" y2="1"><stop stop-color="#416afa" stop-opacity=".24"/><stop offset="1" stop-color="#416afa" stop-opacity=".02"/></linearGradient></defs>
 ${[0, 1, 2, 3, 4].map((i) => `<path d="M30 ${y(i * step)}H470" stroke="#e6ebf4" stroke-dasharray="4 4"/><text x="0" y="${y(i * step) + 4}">${i * step}</text>`).join("")}
 <polygon points="30,170 ${line} 470,170" fill="url(#fill)"/><polyline points="${line}" fill="none" stroke="#315ff4" stroke-width="3" stroke-linejoin="round"/>
 ${entries.map(([d, v], i) => `<circle cx="${x(i)}" cy="${y(v)}" r="4" fill="white" stroke="#315ff4" stroke-width="2"><title>${d} · ${v}</title></circle>${i % Math.ceil(days / 7) ? "" : `<text x="${x(i)}" y="198" text-anchor="middle">${d}</text>`}`).join("")}</svg>`;
}
function home() {
  const list = db.requests,
    total = list.length;
  const count = states.map((s) => list.filter((r) => r.status === s).length);
  const metrics = [
    ["Всего заявок", total, 1, 0],
    ["В ремонте", count[4], 5, 2],
    ["Ожидают", count[3], 2, 3],
    ["Готовы к выдаче", count[5], 11, 5],
  ];
  let start = 0,
    segments = [],
    legend = "";
  count.forEach((v, i) => {
    if ((!v && total) || (!total && ![0, 3, 4, 5].includes(i))) return;
    const end = start + (100 * v) / (total || 1);
    segments.push(colors[i] + " " + start + "% " + end + "%");
    start = end;
    legend += `<div class="legend" style="${color(i)}"><i></i>${states[i]}<b>${v}</b></div>`;
  });
  return `<div class="cards">${metrics.map(([s, v, i, c]) => `<div class="metric"><div><span class="muted">${s}</span><strong>${v}</strong></div><i style="${color(c)}">${icon(i)}</i></div>`).join("")}</div>
 <div class="charts">${panel("Динамика заявок", graph(), `<select aria-label="Период" onchange="days=+this.value;render()">${[7, 14, 30].map((n) => `<option value="${n}" ${days === n ? "selected" : ""}>${n} дней</option>`).join("")}</select>`)}
 ${panel("По статусам", `<div class="donutRow"><div class="donut" style="background:${total ? "conic-gradient(" + segments.join(",") + ")" : "#edf1f8"}"><div>${total}<small>Всего</small></div></div><div>${legend}</div></div>`)}</div>
 ${panel("Последние заявки", requests(list.slice(0, 6)), '<a class="link" href="#requests">Все заявки →</a>')}`;
}
function render() {
  const out = $("#content");
  if (page === "home") {
    out.innerHTML = home();
    return;
  }
  if (page === "requests") {
    out.innerHTML = panel(
      '<input id="query" type="search" aria-label="Поиск" placeholder="Поиск по заявкам…">',
      '<div id="rows"></div>',
      `<select id="filter" aria-label="Статус"><option value="">Все статусы</option>${states.map((s) => `<option>${s}</option>`).join("")}</select>`,
    );
    const filter = () => {
      $("#rows").innerHTML = requests(
        db.requests.filter(
          (r) =>
            (!$("#filter").value || r.status === $("#filter").value) &&
            [
              r.id,
              r.client,
              r.contact,
              r.type,
              r.manufacturer,
              r.model,
              r.master,
              r.description,
            ]
              .join(" ")
              .toLowerCase()
              .includes($("#query").value.trim().toLowerCase()),
        ),
      );
    };
    $("#query").oninput = $("#filter").onchange = filter;
    filter();
    return;
  }
  const sections = {
    clients: [
      "ФИО|Телефон|Почта|Техника",
      (c) => [
        0,
        esc(c.full_name),
        esc(c.phone),
        esc(c.email),
        db.equipment.filter((e) => e.client_id === c.id).length,
      ],
      "client",
      "Добавить клиента",
    ],
    equipment: [
      "Техника|Тип|Серийный номер|Клиент|Статус|История заявок",
      (e) => [
        0,
        device(e),
        esc(e.type),
        esc(e.serial_number),
        esc(db.clients.find((c) => c.id === e.client_id)?.full_name),
        esc(e.status),
        db.requests
          .filter((r) => r.equipment_id === e.id)
          .map((r) => button("view", "#" + r.id, r.id, "link"))
          .join(""),
      ],
      "equipment",
      "Добавить технику",
    ],
    staff: [
      "ФИО|Должность|Телефон|Активные заявки|Логин|Доступ",
      (e) => [
        0,
        esc(e.full_name),
        esc(e.specialization),
        esc(e.phone),
        db.requests.filter((r) => r.master_id === e.id).length,
        esc(e.login),
        '<div class="row">' +
          button(
            "access",
            e.enabled
              ? "Сменить пароль"
              : e.login
                ? "Включить"
                : "Выдать доступ",
            e.id,
            "link",
          ) +
          (e.enabled
            ? button("disable", "Отключить", e.id, "link danger")
            : "") +
          "</div>",
      ],
      "staff",
      "Добавить сотрудника",
    ],
    parts: [
      "Деталь|Артикул|Цена|На складе|Свободно",
      (p) => [
        0,
        esc(p.name),
        esc(p.article),
        rub(p.price),
        p.stock_quantity,
        p.available,
      ],
      "part",
      "Добавить запчасть",
    ],
    payments: [
      "Заявка|Дата|Способ|Статус|Сумма",
      (p) => [
        p.request_id,
        button("view", "#" + p.request_id, p.request_id, "link"),
        date(p.paid_at),
        esc(p.method),
        esc(p.status),
        rub(p.amount),
      ],
    ],
    notifications: [
      "Заявка|Дата|Событие|Доставка",
      (p) => [
        p.request_id,
        button("view", "#" + p.request_id, p.request_id, "link"),
        date(p.created_at),
        esc(p.event_type),
        esc(p.delivery_status),
      ],
    ],
  };
  if (sections[page]) {
    const [head, row, add, label] = sections[page];
    out.innerHTML = panel(
      "Всего · " + db[page].length,
      table(head, db[page].map(row)),
      add ? button(add, label) : "",
    );
    return;
  }
  if (page === "queue") {
    out.innerHTML =
      panel(
        "Задачи по приоритету",
        '<div id="queue"></div>',
        button("claim", isTech() ? "Взять следующую" : "Выдать следующую"),
      ) +
      (isTech()
        ? ""
        : panel(
            "Без мастера",
            requests(
              db.requests.filter(
                (r) => !r.master_id && states.indexOf(r.status) < 6,
              ),
            ),
          ));
    report("queue", "queue-load", (d) =>
      table(
        "Приоритет|В очереди",
        d.by_priority.map((p) => [0, p.priority, p.pending]),
      ),
    );
  } else {
    out.innerHTML =
      panel(
        "Выручка",
        '<div id="income"></div>',
        `<input aria-label="Год" type="number" min="1" max="9998" value="${year}" onchange="income(+this.value)">`,
      ) +
      panel(
        "Мастера",
        table(
          "Мастер|Заявки за всё время|Завершённые работы",
          db.staff
            .filter((m) => m.specialization === "Мастер")
            .map((m) => {
              const assigned = new Set(
                db.assignments
                  .filter((a) => a.employee_id === m.id)
                  .map((a) => a.request_id),
              );
              const completed = db.works.filter(
                (w) =>
                  w.status === "Завершена" &&
                  db.assignments.some(
                    (a) =>
                      a.request_id === w.request_id &&
                      a.employee_id === m.id &&
                      a.assigned_at <= w.ended_at &&
                      (!a.ended_at || a.ended_at >= w.ended_at),
                  ),
              );
              return [0, esc(m.full_name), assigned.size, completed.length];
            }),
        ),
      ) +
      panel(
        "Расход запчастей",
        table(
          "Название|Использовано|Стоимость списаний|Свободно",
          db.parts.map((p) => {
            const rows = db.usage.filter((u) => u.part_id === p.id);
            return [
              0,
              esc(p.name),
              rows.reduce((n, u) => n + u.quantity, 0),
              rows.some((u) => u.unit_price == null)
                ? "Нет цены"
                : rub(rows.reduce((n, u) => n + u.unit_price * u.quantity, 0)),
              p.available || '<span class="danger">Нет в наличии</span>',
            ];
          }),
        ),
      ) +
      panel("Ход ремонта · последние 100 заявок", '<div id="progress"></div>') +
      panel("Совместимость запчастей", '<div id="compat"></div>');
    income(year);
    report("progress", "repair-progress?limit=100", (d) =>
      table(
        "Заявка|Статус|Работы|Ремонты|Завершено|Протоколы|События",
        d.data.map((r) => [
          r.request_id,
          button("view", "#" + r.request_id, r.request_id, "link"),
          pill(r.status),
          r.work_count,
          r.repair_count,
          r.completed_repairs,
          r.diagnostic_report_count,
          r.event_count,
        ]),
      ),
    );
    report("compat", "compatibility", (d) =>
      table(
        "Бренд|Модель|Совместимых деталей",
        (d.data || []).map((r) => [
          0,
          esc(r.manufacturer),
          esc(r.model),
          r.part_count,
        ]),
      ),
    );
  }
}
async function report(id, path, draw) {
  const node = $("#" + id),
    key = (node.dataset.path = path);
  node.textContent = "Загрузка…";
  try {
    const data = await api("reports/" + path);
    if (node.dataset.path === key) node.innerHTML = draw(data);
  } catch (e) {
    if (node.dataset.path === key) node.textContent = e.message;
  }
}
function income(y) {
  report("income", `payments?from=${y}-01-01&to=${y + 1}-01-01`, (d) =>
    table(
      "Месяц|Оплаты|Выручка|Накопительно",
      d.data.map((r) => [
        0,
        r.month.slice(0, 7),
        r.payment_count,
        rub(r.revenue),
        rub(r.cumulative_revenue),
      ]),
    ),
  );
}
function modal(title, html) {
  $("dialog h2").textContent = title;
  $("#body").innerHTML = html;
  $("dialog [role=alert]").textContent = "";
  dialog.showModal();
  dialog.scrollTop = 0;
}
$("#exit").onclick = () => dialog.close();
function view(r) {
  const i = states.indexOf(r.status);
  const act = (a, l, cls = "", repair = 0) => button(a, l, r.id, cls, repair);
  const repairs = db.repairs.filter((x) => x.request_id === r.id);
  let actions = "";
  if (i === 0) actions += act("accept", "Принять технику", "primary");
  if (i === 1 && r.master_id)
    actions += act("start", "Начать диагностику", "primary");
  if (i === 2) actions += act("diagnose", "Записать диагностику", "primary");
  if (i === 3) actions += act("approve", "Подтвердить согласие", "primary");
  if (i === 4)
    actions +=
      act("repair", "Добавить ремонт") +
      act("revise", "Изменить смету") +
      act("ready", "Завершить работу", "primary");
  if (i === 5) actions += act("close", "Оплата и выдача", "primary");
  if (i < 5)
    actions += act(
      "assign",
      r.master_id ? "Сменить мастера" : "Назначить мастера",
    );
  if (i < 5 && !r.master_id) actions += act("enqueue", "В очередь");
  if (i < 6) actions += act("edit", "Изменить описание");
  if (i < 6) actions += act("cancel", "Отменить заявку", "danger");
  modal(
    "Заявка № " + r.id,
    `<div class="row">${pill(r.status)}<span>${date(r.created_at)}</span></div>
 <p>${isTech() ? "" : "<b>" + esc(r.client) + "</b> · " + esc(r.contact) + "<br>"}${esc(r.type)} · ${device(r)}<br>${esc(r.description)}</p>
 <p>Мастер · ${esc(r.master)}<br>Диагностика · ${esc(r.result)} ${r.result ? rub(r.diagnostic_cost) : ""}
 ${r.waiting_reason ? "<br>" + esc(reasons[r.waiting_reason]) : ""}
 ${r.approval_method ? "<br>Согласовано · " + esc(r.approval_method) : ""}</p>
 ${db.works
   .filter((w) => w.request_id === r.id)
   .map((w) => `<p>Работа № ${w.id} · ${esc(w.status)} · ${rub(w.cost)}</p>`)
   .join("")}
 <p><b>${r.total_cost != null ? "Итого" : "Предварительно"} · ${rub(r.total_cost ?? r.preliminary_cost)}</b> ${esc(r.payment || "")}</p>
 ${repairs
   .map(
     (
       x,
     ) => `<div class="block"><b>${esc(x.description)}</b> · ${rub(x.cost)} · ${esc(x.status)}<br>${esc(x.result || "")}
 ${db.reservations
   .filter((p) => p.repair_id === x.id)
   .map((p) => `<br>${esc(p.name)} × ${p.quantity} · ${esc(p.status)}`)
   .join("")}
 ${i === 4 && !["Завершён", "Отменён"].includes(x.status) ? '<div class="row">' + act("reserve", "Резерв детали", "", x.id) + (db.reservations.some((p) => p.repair_id === x.id && p.status === "Активен") ? act("release", "Снять резерв", "", x.id) : "") + act("finish", "Завершить ремонт", "", x.id) + act("discard", "Отменить ремонт", "danger", x.id) + "</div>" : ""}</div>`,
   )
   .join("")}
 <div class="block"><div class="row">${actions}</div></div>
 <div class="block"><b>Назначения мастеров</b>${db.assignments
   .filter((a) => a.request_id === r.id)
   .map(
     (a) =>
       `<p>${esc(db.staff.find((m) => m.id === a.employee_id)?.full_name)} · ${date(a.assigned_at)} — ${a.is_active ? "сейчас" : date(a.ended_at)}</p>`,
   )
   .join("")}</div>
 <div class="block"><b>История статусов</b>${db.history
   .filter((h) => h.request_id === r.id)
   .map(
     (h) =>
       `<p>${date(h.changed_at)} · ${esc(h.new_status)} <small>${esc(reasons[h.reason] || h.reason || "")}</small></p>`,
   )
   .join("")}</div>`,
  );
}
const input = (name, label, opts = "required", type = "text") =>
  `<label>${label}<input type="${type}" name="${name}" ${opts}></label>`;
const cash = (name, label) =>
  input(
    name,
    label + " (₽)",
    'required min="0" step="0.01" max="9999999999.99"',
    "number",
  );
const select = (name, label, values, optional) =>
  `<label class="wide">${label}<select name="${name}" ${optional ? "" : "required"}><option value="${optional ? "0" : ""}">${optional || "Выберите…"}</option>${values.map(([k, v]) => `<option value="${esc(k)}">${esc(v)}</option>`).join("")}</select></label>`;
const text = (label) =>
  `<label class="wide">${label}<textarea name="description" rows="3" required maxlength="4000"></textarea></label>`;
function form(action, r, repair) {
  const staff = (role) =>
    db.staff
      .filter((e) => e.specialization === role)
      .map((e) => [e.id, e.full_name]);

  const contact =
    input("name", "ФИО", 'required maxlength="255"') +
    input("phone", "Телефон", 'required maxlength="30"', "tel");
  const client = select(
    "client",
    "Клиент",
    db.clients.map((c) => [c.id, c.full_name + " · " + (c.phone || c.email)]),
    "Новый клиент",
  );
  const equipment =
    input("type", "Тип техники") +
    input("manufacturer", "Производитель") +
    input("model", "Модель") +
    input("serial", "Серийный номер", 'maxlength="100"');
  const existing = select(
    "equipment",
    "Техника",
    db.equipment.map((e) => [
      e.id,
      [
        e.manufacturer,
        e.model,
        e.serial_number,
        db.clients.find((c) => c.id === e.client_id)?.full_name,
      ].join(" "),
    ]),
    "Новая техника",
  );
  const quantity = input(
    "quantity",
    "Количество",
    'required min="1" step="1"',
    "number",
  );
  const methods = (values) =>
    select(
      "method",
      "Способ",
      values.map((v) => [v, v]),
    );
  const forms = {
    edit: ["Изменить описание", text("Неисправность")],
    release: [
      "Снять резерв",
      select(
        "part",
        "Деталь",
        db.reservations
          .filter((p) => p.repair_id === repair && p.status === "Активен")
          .map((p) => [p.part_id, p.name + " × " + p.quantity]),
      ),
    ],
    create: [
      "Новая заявка",
      existing +
        client +
        contact +
        equipment +
        text("Неисправность"),
      "Создать заявку",
    ],
    client: ["Новый клиент", contact],
    equipment: ["Регистрация техники", client + contact + equipment],
    staff: [
      "Новый сотрудник",
      contact +
        select("role", "Должность", [
          ["Мастер", "Мастер"],
          ["Оператор", "Оператор"],
        ]),
    ],
    part: [
      "Новая запчасть",
      input("name", "Название") +
        input("article", "Артикул", "") +
        cash("price", "Цена") +
        quantity,
    ],
    accept: ["Приём техники", "Подтвердите получение техники.", "Принять"],
    assign: ["Назначение мастера", select("master", "Мастер", staff("Мастер"))],
    enqueue: [
      "Поставить в очередь",
      select(
        "priority",
        "Приоритет",
        [1, 2, 3, 4, 5].map((i) => [i, i === 1 ? "1 · Высший" : i]),
      ),
    ],
    claim: [
      "Выдать следующую задачу",
      isTech()
        ? 'Взять следующую задачу на своё имя?<input type="hidden" name="employee_id" value="' +
          user.employee +
          '">'
        : select("employee_id", "Мастер", staff("Мастер")),
    ],
    start: ["Начать диагностику", "Подтвердите начало диагностики.", "Начать"],
    diagnose: [
      "Диагностика",
      text("Заключение") +
        cash("cost", "Диагностика") +
        cash("price", "Работа") +
        select("reason", "Причина ожидания", Object.entries(reasons)),
    ],
    approve: [
      "Согласование",
      `<span class="wide">Клиент согласовал сумму ${rub(r?.preliminary_cost)} без учёта деталей.</span>` +
        methods(["По телефону", "Лично", "В переписке"]),
      "Начать ремонт",
    ],
    revise: [
      "Повторное согласование",
      cash("price", "Новая стоимость работы"),
      "На согласование",
    ],
    repair: [
      "Новый ремонт",
      text("Описание ремонта") + cash("cost", "Входит в стоимость работы"),
    ],
    reserve: [
      "Зарезервировать деталь",
      select(
        "part",
        "Деталь",
        db.parts
          .filter((p) => p.available > 0)
          .map((p) => [
            p.id,
            p.name + " · " + rub(p.price) + " · доступно " + p.available,
          ]),
      ) + quantity,
    ],
    finish: [
      "Завершение ремонта",
      text("Результат") +
        '<span class="wide">Все детали в резерве этого ремонта будут списаны со склада.</span>',
      "Завершить",
    ],
    discard: [
      "Отмена ремонта",
      "Резерв деталей будет снят.",
      "Отменить ремонт",
    ],
    ready: [
      "Завершение работы",
      "Рассчитать итоговую стоимость и подготовить технику к выдаче?",
      "Подготовить",
    ],
    close: [
      "Оплата и выдача",
      `<b class="wide">Итого · ${rub(r?.total_cost)}</b>` +
        (r?.total_cost
          ? methods(["Карта", "Наличные", "Перевод"])
          : '<input type="hidden" name="method" value="Не требуется">'),
      "Подтвердить выдачу и расчёт",
    ],
    cancel: [
      "Отмена заявки",
      input("reason", "Причина", 'required maxlength="255"'),
      "Отменить заявку",
    ],
  };
  const [title, fields, submit] = forms[action];
  modal(
    title,
    `<form><div class="fields">${fields}</div><div class="row">${r ? button("view", "Назад", r.id) : ""}<button class="primary" type="submit">${submit || "Сохранить"}</button></div></form>`,
  );
  const f = $("dialog form");
  if (action === "edit") f.elements.description.value = r.description;
  if (["create", "equipment"].includes(action)) {
    f.onchange = () => {
      const existing = +f.elements.equipment?.value > 0;
      for (const el of f.elements) {
        if (!el.name) continue;
        const hide =
          (existing &&
            ["client", "type", "manufacturer", "model", "serial"].includes(
              el.name,
            )) ||
          ((existing || +f.elements.client.value > 0) &&
            ["name", "phone"].includes(el.name));
        el.disabled = el.parentElement.hidden = hide;
      }
    };
    f.onchange();
  }
  f.onsubmit = async (e) => {
    e.preventDefault();
    const values = Object.fromEntries(new FormData(f));
    for (const k of [
      "client",
      "equipment",
      "master",
      "part",
      "priority",
      "employee_id",
      "quantity",
    ])
      if (k in values) values[k] = Number(values[k]);
    const btn = f.querySelector("[type=submit]");
    btn.disabled = true;
    try {
      let result;
      if (action === "enqueue")
        result = await api("queue/enqueue", { request_id: r.id, ...values });
      else if (action === "claim") result = await api("queue/claim", values);
      else
        result = await api("center/action", {
          action,
          ...values,
          id: r?.id,
          old: r?.status,
          repair,
        });
      dialog.close();
      await load();
      const id =
        result.request_id || r?.id || (action === "create" ? result.id : 0);
      const current = db?.requests.find((x) => x.id === id);
      if (current) view(current);
      else toast(id ? "Сохранено · № " + id : "Сохранено");
    } catch (err) {
      $("dialog [role=alert]").textContent = err.message;
      btn.disabled = false;
    }
  };
}
document.addEventListener("click", (e) => {
  const target = e.target.closest("[data-action],tr[data-id]");
  if (!target) return;
  e.preventDefault();
  if (!db) {
    toast("Нет подключения к базе");
    return;
  }
  const { action = "view", id, repair } = target.dataset;
  if (!can(action)) return;
  if (action === "access" || action === "disable") {
    accessForm(+id, action === "disable");
    return;
  }
  const r = db.requests.find((x) => x.id === +id);
  if (action === "view") {
    if (r) view(r);
  } else form(action, r, +repair || 0);
});
let user,
  rights = [],
  allowedPages = [];
const can = (action) => action === "view" || rights.includes(action);
const isTech = () => user?.role === "Мастер";
function signedOut() {
  version++;
  user = null;
  rights = [];
  allowedPages = [];
  db = null;
  dialog.close();
  $("#body").replaceChildren();
  $("#content").replaceChildren();
  $("nav").replaceChildren();
  $("#profile").replaceChildren();
  $("aside").hidden = $("main").hidden = true;
  $("#signin").hidden = false;
  $("#login").reset();
  $("#loginError").textContent = "";
  $("#login input").focus();
}
async function identify() {
  const { user: account, actions } = await api("me");
  user = account;
  rights = actions;
  allowedPages = isTech()
    ? ["home", "requests", "queue", "parts"]
    : Object.keys(pages).filter(
        (k) => can("staff") || !["staff", "reports"].includes(k),
      );
  $("header [data-action=create]").hidden = !can("create");
  $("#profile").innerHTML =
    esc(user.name) +
    "<small>" +
    esc(user.role === user.name ? user.login : user.role) +
    "</small>";
  $("#signin").hidden = true;
  $("aside").hidden = $("main").hidden = false;
  await load();
}
$("#login").onsubmit = async (e) => {
  e.preventDefault();
  const form = e.target;
  $("#loginError").textContent = "";
  $("#login button").disabled = true;
  try {
    await api("login", Object.fromEntries(new FormData(form)));
    form.reset();
    await identify();
  } catch (err) {
    $("#loginError").textContent = err.message;
  } finally {
    $("#login button").disabled = false;
  }
};
$("#logout").onclick = async () => {
  try {
    await api("logout", {});
    signedOut();
    history.replaceState(null, "", "/");
  } catch (err) {
    if (user) toast(err.message);
  }
};
function accessForm(id, disable) {
  const e = db.staff.find((x) => x.id === id);
  modal(
    disable ? "Отключить доступ" : "Доступ сотрудника",
    `<form><p>${esc(e.full_name)} · ${esc(e.specialization)}</p>
 ${disable ? "" : '<div class="fields">' + input("login", "Логин", 'required minlength="3" maxlength="48" autocomplete="off"') + input("password", "Новый пароль", 'required minlength="10" autocomplete="new-password"', "password") + "</div><small>Логин латиницей. Пароль от 10 символов.</small>"}
 <p>Открытые сессии сотрудника будут завершены.</p>
 <p><button class="primary">${disable ? "Отключить" : "Сохранить доступ"}</button></p></form>`,
  );
  const f = $("dialog form");
  if (!disable) f.elements.login.value = e.login || "";
  f.onsubmit = async (event) => {
    event.preventDefault();
    f.querySelector("button").disabled = true;
    try {
      await api("access", {
        employee: id,
        disable,
        ...Object.fromEntries(new FormData(f)),
      });
      f.reset();
      dialog.close();
      await load();
      toast("Доступ обновлён");
    } catch (err) {
      $("dialog [role=alert]").textContent = err.message;
      f.querySelector("button").disabled = false;
    }
  };
}
window.addEventListener("focus", async () => {
  if (!user) return;
  try {
    const data = await api("me");
    if (data.user.login !== user?.login || data.user.role !== user?.role)
      location.reload();
  } catch {}
});
identify().catch((err) => {
  signedOut();
  if (err.message !== "Войдите в систему")
    $("#loginError").textContent = err.message;
});
