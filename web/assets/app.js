/* Daily Route & Job Sequencer — the local interface.
 *
 * Three rules this file keeps, because they are the difference between a tool
 * a dispatcher can trust and one that quietly lies to them:
 *
 *   1. A figure that was measured and a figure that was guessed are never
 *      drawn the same way. Captured start and stop times are marked as facts;
 *      everything else is marked as an estimate.
 *   2. Nothing that failed is allowed to look like something that worked. A
 *      call that could not be fitted, a locality with no travel estimate and a
 *      call nobody has been given all appear as loud panels above the plan,
 *      never as an absence.
 *   3. A message this tool wrote is never shown as a message that was sent.
 */
(function () {
  "use strict";

  var state = null;
  var currentTab = "plan";
  var flashTimer = null;

  /* ---------- plumbing ---------- */

  function el(tag, props, kids) {
    var node = document.createElement(tag);
    if (props) {
      Object.keys(props).forEach(function (key) {
        if (key === "class") { node.className = props[key]; }
        else if (key === "text") { node.textContent = props[key]; }
        else if (key === "html") { node.innerHTML = props[key]; }
        else if (props[key] === true) { node.setAttribute(key, ""); }
        else if (props[key] !== null && props[key] !== false && props[key] !== undefined) {
          node.setAttribute(key, String(props[key]));
        }
      });
    }
    (kids || []).forEach(function (kid) {
      if (kid === null || kid === undefined || kid === false) { return; }
      node.appendChild(typeof kid === "string" ? document.createTextNode(kid) : kid);
    });
    return node;
  }

  function clear(node) { while (node.firstChild) { node.removeChild(node.firstChild); } }

  function flash(message, level) {
    var box = document.getElementById("flash");
    box.textContent = message;
    box.setAttribute("data-level", level || "");
    box.hidden = false;
    if (flashTimer) { window.clearTimeout(flashTimer); }
    flashTimer = window.setTimeout(function () { box.hidden = true; }, 9000);
  }

  function api(method, path, body) {
    var options = { method: method, headers: { "Accept": "application/json" } };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      var type = response.headers.get("Content-Type") || "";
      if (type.indexOf("application/json") < 0) {
        if (!response.ok) { throw new Error("the tool answered with " + response.status); }
        return response.text();
      }
      return response.json().then(function (payload) {
        if (!response.ok) { throw new Error(payload.error || ("the tool answered with " + response.status)); }
        return payload;
      });
    });
  }

  function val(id) { return document.getElementById(id).value.trim(); }
  function num(id) {
    var raw = document.getElementById(id).value.trim();
    return raw === "" ? null : Number(raw);
  }
  function setVal(id, value) { document.getElementById(id).value = value === null || value === undefined ? "" : value; }

  function planFrom() {
    var raw = val("planfrom");
    return raw === "" ? "" : "?from=" + encodeURIComponent(raw);
  }

  function minutesText(n) { return n === 1 ? "1 min" : n + " min"; }

  function option(value, label) { return el("option", { value: value, text: label }); }

  function fillSelect(id, items, placeholder, selected) {
    var select = document.getElementById(id);
    var keep = selected !== undefined ? selected : select.value;
    clear(select);
    if (placeholder !== null) { select.appendChild(option("", placeholder)); }
    items.forEach(function (item) { select.appendChild(option(item.value, item.label)); });
    select.value = keep || "";
  }

  function zoneOptions() {
    return (state.zones || []).map(function (zone) {
      return { value: zone.code, label: zone.name + (zone.withinMinutes < 0 ? " (no within-locality estimate)" : "") };
    });
  }

  function techOptions() {
    return (state.technicians || []).map(function (tech) {
      return { value: tech.id, label: tech.name + " · " + tech.shiftFrom + "–" + tech.shiftTo };
    });
  }

  function serviceOptions() {
    return (state.services || []).map(function (service) {
      return { value: service.key, label: service.label + " · " + minutesText(service.estimateMinutes) };
    });
  }

  function zoneName(code) {
    var found = (state.zones || []).filter(function (zone) { return zone.code === code; })[0];
    return found ? found.name : (code || "(no locality)");
  }

  function techName(id) {
    var found = (state.technicians || []).filter(function (tech) { return tech.id === id; })[0];
    return found ? found.name : (id || "");
  }

  /* ---------- today's plan ---------- */

  function renderPlan() {
    var body = document.getElementById("plan-body");
    var alerts = document.getElementById("plan-alerts");
    var counts = document.getElementById("plan-counts");
    clear(body); clear(alerts); clear(counts);
    document.getElementById("plan-export").setAttribute("href", "api/day-plan.csv" + planFrom());

    api("GET", "api/plan" + planFrom()).then(function (day) {
      var conflicts = [];
      day.plans.forEach(function (plan) {
        plan.conflicts.forEach(function (clash) {
          conflicts.push({ plan: plan, clash: clash });
        });
      });

      [
        { n: day.placed, l: "calls in a plan", cls: "green" },
        { n: conflicts.length, l: "could not be fitted", cls: conflicts.length ? "red" : "" },
        { n: day.unassigned.length, l: "assigned to nobody", cls: day.unassigned.length ? "red" : "" },
        { n: day.missingTravel.length, l: "travel estimates missing", cls: day.missingTravel.length ? "amber" : "" }
      ].forEach(function (count) {
        counts.appendChild(el("div", { class: "c " + count.cls }, [
          el("div", { class: "n", text: String(count.n) }),
          el("div", { class: "l", text: count.l })
        ]));
      });

      if (conflicts.length) {
        alerts.appendChild(el("div", { class: "alert" }, [
          el("h3", { text: conflicts.length + " call(s) could not be fitted — these promises are not kept by this plan" }),
          el("p", { text: "Each one is named with what stopped it. None of them has been quietly moved to another time or another day." }),
          el("ul", null, conflicts.map(function (row) {
            return el("li", null, [
              el("span", { class: "what", text: row.clash.customer + " · " + row.clash.jobId }),
              el("span", { class: "kindtag", text: row.clash.kind.replace(/-/g, " ") }),
              el("span", { class: "detail", text: row.clash.detail }),
              row.clash.afterCustomer
                ? el("span", { class: "detail", text: "Blocked behind " + row.clash.afterCustomer + " on " + row.plan.techName + "'s day." })
                : null
            ]);
          }))
        ]));
      }

      if (day.unassigned.length) {
        alerts.appendChild(el("div", { class: "alert" }, [
          el("h3", { text: day.unassigned.length + " call(s) are not assigned to anybody" }),
          el("p", { text: "These customers are expecting somebody and nobody is going. An empty plan is not a finished day." }),
          el("ul", null, day.unassigned.map(function (job) {
            return el("li", null, [
              el("span", { class: "what", text: job.customer + " · " + job.id }),
              el("span", { class: "detail", text: zoneName(job.zone) + " · " + minutesText(job.minutes)
                + (job.windowFrom ? " · window " + job.windowFrom + "–" + job.windowTo : " · no window agreed") })
            ]);
          }))
        ]));
      }

      if (day.missingTravel.length) {
        alerts.appendChild(el("div", { class: "alert amber" }, [
          el("h3", { text: day.missingTravel.length + " travel estimate(s) are missing" }),
          el("p", { text: "No figure has been assumed for these. Calls that need one of them cannot be sequenced until you enter it under People & localities." }),
          el("ul", null, day.missingTravel.map(function (leg) {
            return el("li", null, [
              el("span", { class: "what", text: zoneName(leg.from) + " → " + zoneName(leg.to) }),
              el("span", { class: "detail", text: leg.basis })
            ]);
          }))
        ]));
      }

      if (!day.plans.length) {
        body.appendChild(el("p", { class: "empty", text: "No technician is on the board, so there is no plan. Add one under People & localities." }));
        return;
      }

      day.plans.forEach(function (plan) { body.appendChild(renderTechDay(plan)); });
    }).catch(function (err) { flash(err.message, "bad"); });
  }

  function renderTechDay(plan) {
    var card = el("div", { class: "techday" }, [
      el("h3", null, [
        plan.techName,
        el("span", { class: "shift", text: "shift " + plan.shiftFrom + "–" + plan.shiftTo
          + " · starts in " + plan.zoneName + " · planned from " + (plan.planFrom || plan.shiftFrom) })
      ]),
      el("div", { class: "totals" }, [
        el("span", { text: plan.placements.length + " call(s)" }),
        el("span", { text: "travel " + minutesText(plan.travelMinutes) + " (your estimates)" }),
        el("span", { text: "work " + minutesText(plan.workMinutes) }),
        el("span", { text: "waiting " + minutesText(plan.idleMinutes) }),
        el("span", { text: plan.finishAt ? "finishes about " + plan.finishAt : "nothing to finish" })
      ])
    ]);

    if (!plan.placements.length) {
      card.appendChild(el("p", { class: "nothing", text: plan.conflicts.length
        ? "Nothing could be placed on this technician's day — see the calls that could not be fitted above."
        : "No calls on this technician's day. That is an empty day, not a finished one." }));
      return card;
    }

    plan.placements.forEach(function (place) { card.appendChild(renderStop(place)); });
    return card;
  }

  function renderStop(place) {
    var cls = "stop";
    if (place.captured && place.status === "done") { cls += " captured"; }
    if (place.status === "started") { cls += " running"; }

    var travelCell = place.travel.known
      ? el("dd", { class: "guess", text: minutesText(place.travel.minutes) })
      : el("dd", { class: "fact", text: "NO ESTIMATE" });

    var times = el("dl", null, [
      el("div", null, [el("dt", { text: "Arrive" }), el("dd", { class: place.captured ? "fact" : "guess", text: place.arriveAt || "—" })]),
      el("div", null, [el("dt", { text: place.captured ? "Started" : "Start" }), el("dd", { class: place.captured ? "fact" : "guess", text: place.startAt || "—" })]),
      el("div", null, [el("dt", { text: place.captured && place.status === "done" ? "Finished" : "Finish" }), el("dd", { class: place.captured && place.status === "done" ? "fact" : "guess", text: place.endAt || "—" })]),
      el("div", null, [el("dt", { text: "Travel" }), travelCell]),
      el("div", null, [el("dt", { text: "Planned" }), el("dd", { text: minutesText(place.minutes) })]),
      el("div", null, [el("dt", { text: "Window" }), el("dd", { text: place.windowFrom ? place.windowFrom + "–" + place.windowTo : "none agreed" })])
    ]);

    var node = el("div", { class: cls }, [
      el("div", { class: "head" }, [
        el("span", { class: "order", text: "#" + place.position }),
        el("span", { class: "name", text: place.customer }),
        el("span", { class: "place", text: place.zoneName + (place.address ? " · " + place.address : "") }),
        place.captured
          ? el("span", { class: "tagline fact", text: place.status === "done" ? "captured" : "running" })
          : el("span", { class: "tagline guess", text: "estimate" }),
        place.pinned ? el("span", { class: "tagline pinned", text: "placed by hand" }) : null
      ]),
      times
    ]);

    if (place.why.length) {
      node.appendChild(el("details", { class: "why", open: true }, [
        el("summary", { text: "Why this call is here" }),
        el("ul", null, place.why.map(function (line) { return el("li", { text: line }); }))
      ]));
    }
    if (place.warnings.length) {
      node.appendChild(el("ul", { class: "warn" }, place.warnings.map(function (line) {
        return el("li", { text: "⚠ " + line });
      })));
    }

    var acts = el("div", { class: "acts" });
    if (!place.captured) {
      acts.appendChild(button("Start now", function () { capture("start", place.jobId); }));
    } else if (place.status === "started") {
      acts.appendChild(button("Stop now", function () { capture("stop", place.jobId); }));
    }
    if (place.status !== "done") {
      acts.appendChild(button("Write the arrival message", function () { prepareMessage(place.jobId); }));
    }
    node.appendChild(acts);
    return node;
  }

  function button(label, handler, cls) {
    var node = el("button", { type: "button", class: cls || "", text: label });
    node.addEventListener("click", handler);
    return node;
  }

  function capture(which, jobId) {
    api("POST", "api/" + which, { jobId: jobId })
      .then(function (job) {
        flash(which === "start"
          ? "Started " + job.customer + "'s call at " + job.actualStart + ". Every arrival behind it has been worked out again."
          : "Finished " + job.customer + "'s call at " + job.actualEnd + ". Check the customer ETAs for anything that has gone stale.", "ok");
        refresh();
      })
      .catch(function (err) { flash(err.message, "bad"); });
  }

  /* ---------- calls ---------- */

  function renderJobs() {
    var tbody = document.querySelector("#jobs-table tbody");
    clear(tbody);
    var jobs = state.jobs || [];
    document.getElementById("jobs-empty").hidden = jobs.length > 0;

    jobs.forEach(function (job) {
      var told = job.notify === "sent" ? "told " + job.promisedFrom + "–" + job.promisedTo
        : job.notify === "prepared" ? "message written, NOT sent"
          : "not written to";
      var row = el("tr", { class: job.status === "cancelled" ? "gone" : "" }, [
        el("td", { class: "mono", text: job.id }),
        el("td", null, [job.customer, el("span", { class: "sub2", text: job.phone || "no phone number" })]),
        el("td", { text: zoneName(job.zone) }),
        el("td", { class: "mono", text: job.windowFrom ? job.windowFrom + "–" + job.windowTo : "none" }),
        el("td", { class: "num", text: String(job.minutes) }),
        el("td", { text: job.techId ? techName(job.techId) : "—" }),
        el("td", { class: "num", text: job.pin ? String(job.pin) : "—" }),
        el("td", null, [el("span", { class: "tagline " + (job.status === "done" ? "fact" : job.status === "cancelled" ? "gone" : ""), text: job.status })]),
        el("td", null, [el("span", { class: "tagline " + (job.notify === "sent" ? "fact" : job.notify === "prepared" ? "guess" : ""), text: told })]),
        el("td", { class: "acts" }, [
          button("Edit", function () { editJob(job); }),
          job.status === "cancelled"
            ? button("Restore", function () { setStatus(job.id, "planned"); })
            : button("Cancel", function () { setStatus(job.id, "cancelled"); }),
          button("Delete", function () { removeJob(job.id); }, "danger")
        ])
      ]);
      tbody.appendChild(row);
    });

    fillSelect("j-zone", zoneOptions(), "— choose a locality —");
    fillSelect("j-service", serviceOptions(), "— no service type —");
    fillSelect("j-tech", techOptions(), "— nobody yet —");
  }

  function editJob(job) {
    setVal("j-id", job.id);
    setVal("j-customer", job.customer);
    setVal("j-phone", job.phone);
    document.getElementById("j-zone").value = job.zone;
    document.getElementById("j-service").value = job.service || "";
    setVal("j-minutes", job.minutes);
    setVal("j-window-from", job.windowFrom);
    setVal("j-window-to", job.windowTo);
    document.getElementById("j-tech").value = job.techId || "";
    setVal("j-pin", job.pin);
    setVal("j-notes", job.notes);
    document.getElementById("j-id").focus();
    flash("Editing " + job.customer + "'s call. Saving keeps any captured start and stop times.", "");
  }

  function setStatus(jobId, status) {
    api("POST", "api/status", { jobId: jobId, status: status })
      .then(function () { refresh(); })
      .catch(function (err) { flash(err.message, "bad"); });
  }

  function removeJob(jobId) {
    if (!window.confirm("Delete call " + jobId + " outright? Cancelling it instead keeps it visible so nobody rings the customer twice.")) { return; }
    api("DELETE", "api/job?id=" + encodeURIComponent(jobId))
      .then(function () { flash("Call " + jobId + " deleted.", "ok"); refresh(); })
      .catch(function (err) { flash(err.message, "bad"); });
  }

  /* ---------- customer ETAs ---------- */

  function renderEtas() {
    var body = document.getElementById("etas-body");
    clear(body);
    api("GET", "api/promises" + planFrom()).then(function (payload) {
      var promises = payload.promises || [];
      if (!promises.length) {
        body.appendChild(el("p", { class: "empty", text: "No customer has been written to and no call is in a plan yet. Nobody has been promised anything." }));
        return;
      }
      var stale = promises.filter(function (p) { return p.stale; });
      if (stale.length) {
        body.appendChild(el("div", { class: "alert" }, [
          el("h3", { text: stale.length + " customer(s) were given a time this plan no longer keeps" }),
          el("p", { text: "Write to them again. A promise left on screen that the day has already overtaken is worse than no promise at all." })
        ]));
      }
      promises.forEach(function (promise) { body.appendChild(renderPromise(promise)); });
    }).catch(function (err) { flash(err.message, "bad"); });
  }

  function renderPromise(promise) {
    var cls = "promise " + (promise.stale ? "stale" : promise.notify);
    var node = el("div", { class: cls }, [
      el("div", { class: "head" }, [
        el("span", { class: "name", text: promise.customer }),
        el("span", { class: "tagline " + (promise.notify === "sent" ? "fact" : promise.notify === "prepared" ? "guess" : ""),
          text: promise.notify === "sent" ? "customer was told" : promise.notify === "prepared" ? "written, NOT sent" : "nothing written" }),
        promise.techName ? el("span", { class: "place", text: promise.techName }) : null,
        promise.placed
          ? el("span", { class: "place", text: "plan now says " + promise.nowFrom + "–" + promise.nowTo + " (estimate)" })
          : el("span", { class: "tagline gone", text: "not in the plan" })
      ]),
      promise.toldFrom ? el("p", { class: "action", text: "Told: " + promise.toldFrom + "–" + promise.toldTo
        + (promise.toldAt ? ", written at " + promise.toldAt : "") }) : null,
      el("p", { class: "action", text: promise.action })
    ]);
    if (promise.assumptions && promise.assumptions.length) {
      node.appendChild(el("details", { class: "assume" }, [
        el("summary", { text: "What this arrival time rests on" }),
        el("ul", null, promise.assumptions.map(function (line) { return el("li", { text: line }); }))
      ]));
    }
    var acts = el("div", { class: "acts" }, [
      promise.placed ? button(promise.notify === "none" ? "Write the message" : "Write it again", function () { prepareMessage(promise.jobId); }) : null,
      promise.notify === "prepared" ? button("I have sent it", function () { markSent(promise.jobId); }) : null,
      promise.notify !== "none" ? button("Clear what was written", function () { clearNotice(promise.jobId); }) : null
    ]);
    node.appendChild(acts);
    return node;
  }

  function prepareMessage(jobId) {
    var from = val("planfrom");
    api("POST", "api/message", from ? { jobId: jobId, from: from } : { jobId: jobId })
      .then(function (message) {
        showMessage(message);
        switchTab("etas");
        refresh();
      })
      .catch(function (err) { flash(err.message, "bad"); });
  }

  function showMessage(message) {
    var box = document.getElementById("message-box");
    clear(box);
    var area = el("textarea", { readonly: true, "aria-label": "The message to send" });
    area.value = message.text;

    var acts = el("div", { class: "acts" });
    if (message.whatsapp) {
      acts.appendChild(el("a", { class: "btn primary", href: message.whatsapp, target: "_blank", rel: "noopener noreferrer", text: "Open WhatsApp on this device" }));
      acts.appendChild(el("a", { class: "btn ghost", href: message.sms, text: "Open your SMS app" }));
    }
    acts.appendChild(button("Copy the text", function () {
      area.select();
      try {
        document.execCommand("copy");
        flash("Copied. It is still not sent until you send it.", "");
      } catch (e) { flash("Select the text and copy it yourself.", ""); }
    }));
    acts.appendChild(button("I have sent it", function () { markSent(message.jobId); }));

    box.appendChild(el("div", { class: "msgbox" }, [
      el("h3", { text: "Message for " + message.customer + ", " + message.from + "–" + message.to }),
      el("p", { class: "state", text: "PREPARED — NOT SENT. This tool has no network access and cannot send anything. "
        + "Tap a link below to send it from this device with your own number, then mark it sent." }),
      message.problem ? el("p", { class: "state", text: "⚠ " + message.problem }) : null,
      area,
      acts
    ]));
  }

  function markSent(jobId) {
    api("POST", "api/message-sent", { jobId: jobId })
      .then(function (job) { flash("Recorded that you sent " + job.customer + "'s message.", "ok"); clear(document.getElementById("message-box")); refresh(); })
      .catch(function (err) { flash(err.message, "bad"); });
  }

  function clearNotice(jobId) {
    api("DELETE", "api/message?id=" + encodeURIComponent(jobId))
      .then(function () { clear(document.getElementById("message-box")); refresh(); })
      .catch(function (err) { flash(err.message, "bad"); });
  }

  /* ---------- people and localities ---------- */

  function renderPeople() {
    var techs = document.querySelector("#techs-table tbody");
    clear(techs);
    (state.technicians || []).forEach(function (tech) {
      techs.appendChild(el("tr", null, [
        el("td", { class: "mono", text: tech.id }),
        el("td", null, [tech.name, el("span", { class: "sub2", text: tech.phone || "no phone number" })]),
        el("td", { text: zoneName(tech.startZone) }),
        el("td", { class: "mono", text: tech.shiftFrom + "–" + tech.shiftTo }),
        el("td", { text: tech.skills || "—" }),
        el("td", { class: "acts" }, [
          button("Edit", function () {
            setVal("t-id", tech.id); setVal("t-name", tech.name); setVal("t-phone", tech.phone);
            document.getElementById("t-zone").value = tech.startZone;
            setVal("t-from", tech.shiftFrom); setVal("t-to", tech.shiftTo); setVal("t-skills", tech.skills);
          }),
          button("Remove", function () {
            if (!window.confirm("Take " + tech.name + " off the board? Their calls stay on it, assigned to nobody.")) { return; }
            api("DELETE", "api/technician?id=" + encodeURIComponent(tech.id))
              .then(function (out) { flash(out.unassigned + " call(s) are now assigned to nobody.", out.unassigned ? "bad" : "ok"); refresh(); })
              .catch(function (err) { flash(err.message, "bad"); });
          }, "danger")
        ])
      ]));
    });
    document.getElementById("techs-empty").hidden = (state.technicians || []).length > 0;

    var zones = document.querySelector("#zones-table tbody");
    clear(zones);
    (state.zones || []).forEach(function (zone) {
      zones.appendChild(el("tr", null, [
        el("td", { class: "mono", text: zone.code }),
        el("td", { text: zone.name }),
        zone.withinMinutes < 0
          ? el("td", { class: "nomark", text: "NO ESTIMATE" })
          : el("td", { class: "num", text: minutesText(zone.withinMinutes) }),
        el("td", { text: zone.note || "—" }),
        el("td", { class: "acts" }, [
          button("Edit", function () {
            setVal("z-code", zone.code); setVal("z-name", zone.name);
            setVal("z-within", zone.withinMinutes < 0 ? "" : zone.withinMinutes); setVal("z-note", zone.note);
          }),
          button("Remove", function () {
            api("DELETE", "api/zone?code=" + encodeURIComponent(zone.code))
              .then(function () { refresh(); })
              .catch(function (err) { flash(err.message, "bad"); });
          }, "danger")
        ])
      ]));
    });

    var travel = document.querySelector("#travel-table tbody");
    clear(travel);
    (state.travel || []).forEach(function (estimate) {
      travel.appendChild(el("tr", null, [
        el("td", { text: zoneName(estimate.from) }),
        el("td", { text: zoneName(estimate.to) }),
        el("td", { class: "num", text: String(estimate.minutes) }),
        el("td", { text: estimate.setBy || "—" }),
        el("td", { class: "mono", text: estimate.setOn || "—" }),
        el("td", { class: "acts" }, [
          button("Remove", function () {
            api("DELETE", "api/travel?from=" + encodeURIComponent(estimate.from) + "&to=" + encodeURIComponent(estimate.to))
              .then(function () { refresh(); })
              .catch(function (err) { flash(err.message, "bad"); });
          }, "danger")
        ])
      ]));
    });

    var missing = document.getElementById("travel-missing");
    clear(missing);
    if ((state.missingTravel || []).length) {
      missing.appendChild(el("div", { class: "alert amber" }, [
        el("h3", { text: state.missingTravel.length + " pair(s) of localities today's work needs and you have not estimated" }),
        el("ul", null, state.missingTravel.map(function (leg) {
          return el("li", null, [
            el("span", { class: "what", text: zoneName(leg.from) + " → " + zoneName(leg.to) }),
            el("span", { class: "detail", text: leg.basis })
          ]);
        }))
      ]));
    }

    var services = document.querySelector("#services-table tbody");
    clear(services);
    (state.services || []).forEach(function (service) {
      services.appendChild(el("tr", null, [
        el("td", { class: "mono", text: service.key }),
        el("td", { text: service.label }),
        el("td", { class: "num", text: minutesText(service.estimateMinutes) }),
        el("td", { class: "acts" }, [
          button("Edit", function () {
            setVal("s-key", service.key); setVal("s-label", service.label); setVal("s-minutes", service.estimateMinutes);
          }),
          button("Remove", function () {
            api("DELETE", "api/service?key=" + encodeURIComponent(service.key))
              .then(function () { refresh(); })
              .catch(function (err) { flash(err.message, "bad"); });
          }, "danger")
        ])
      ]));
    });

    fillSelect("t-zone", zoneOptions(), "— choose a locality —");
    fillSelect("v-from", zoneOptions(), "— from —");
    fillSelect("v-to", zoneOptions(), "— to —");
  }

  /* ---------- how long things take ---------- */

  function renderAccuracy() {
    var body = document.getElementById("accuracy-body");
    var tbody = document.querySelector("#captured-table tbody");
    clear(body); clear(tbody);
    api("GET", "api/accuracy").then(function (payload) {
      if (!payload.services.length) {
        body.appendChild(el("p", { class: "empty", text: "No service types on the board yet." }));
      }
      payload.services.forEach(function (row) {
        var cls = "acc " + (row.unknown ? "nodata" : row.difference > 0 ? "over" : row.difference < 0 ? "under" : "");
        body.appendChild(el("div", { class: cls }, [
          el("h4", { text: row.label }),
          row.unknown
            ? el("div", { class: "figures" }, [el("span", { text: "your estimate " + minutesText(row.estimate) }), el("span", { text: "no finished calls" })])
            : el("div", { class: "figures" }, [
              el("span", { text: "your estimate " + minutesText(row.estimate) }),
              el("span", { text: "average " + minutesText(row.meanMinutes) }),
              el("span", { text: "range " + row.shortest + "–" + row.longest }),
              el("span", { text: row.jobs + " finished" }),
              el("span", { text: row.over + " over" })
            ]),
          el("p", { class: "advice", text: row.advice })
        ]));
      });

      payload.jobs.forEach(function (row) {
        tbody.appendChild(el("tr", null, [
          el("td", { class: "mono", text: row.jobId }),
          el("td", { text: row.customer }),
          el("td", { text: row.service || "—" }),
          el("td", { class: "mono", text: row.start }),
          el("td", { class: "mono", text: row.end }),
          el("td", { class: "num", text: String(row.estimate) }),
          el("td", { class: "num", text: String(row.actual) }),
          el("td", { class: "num", text: (row.over > 0 ? "+" : "") + row.over })
        ]));
      });
      document.getElementById("captured-empty").hidden = payload.jobs.length > 0;
    }).catch(function (err) { flash(err.message, "bad"); });
  }

  /* ---------- settings ---------- */

  function renderSettings() {
    setVal("c-firm", state.settings.firm);
    setVal("c-day", state.day || state.today);
    setVal("c-window", state.settings.windowMinutes);
    setVal("c-wrap", state.settings.wrapMinutes);
    setVal("c-drift", state.settings.driftMinutes);
    document.getElementById("data-file-full").textContent = state.dataFile;
    document.getElementById("data-file").textContent = state.dataFile.split("/").pop();
    document.getElementById("data-file").setAttribute("title", state.dataFile);
  }

  /* ---------- tabs and wiring ---------- */

  function switchTab(name) {
    currentTab = name;
    Array.prototype.forEach.call(document.querySelectorAll(".tabs button"), function (tab) {
      tab.setAttribute("aria-pressed", tab.getAttribute("data-tab") === name ? "true" : "false");
    });
    Array.prototype.forEach.call(document.querySelectorAll(".panel"), function (panel) {
      panel.hidden = panel.id !== "panel-" + name;
    });
    renderTab();
  }

  function renderTab() {
    if (!state) { return; }
    if (currentTab === "plan") { renderPlan(); }
    else if (currentTab === "jobs") { renderJobs(); }
    else if (currentTab === "etas") { renderEtas(); }
    else if (currentTab === "people") { renderPeople(); }
    else if (currentTab === "howlong") { renderAccuracy(); }
    else if (currentTab === "data") { renderSettings(); }
  }

  function refresh() {
    return api("GET", "api/state").then(function (payload) {
      state = payload;
      document.getElementById("caveat").textContent = payload.caveat;
      renderTab();
    }).catch(function (err) { flash(err.message, "bad"); });
  }

  function submit(formId, handler) {
    document.getElementById(formId).addEventListener("submit", function (event) {
      event.preventDefault();
      handler().then(function (message) {
        if (message) { flash(message, "ok"); }
        refresh();
      }).catch(function (err) { flash(err.message, "bad"); });
    });
  }

  function start() {
    Array.prototype.forEach.call(document.querySelectorAll(".tabs button"), function (tab) {
      tab.addEventListener("click", function () { switchTab(tab.getAttribute("data-tab")); });
    });
    document.getElementById("planfrom-now").addEventListener("click", function () {
      setVal("planfrom", state && state.now ? state.now : "");
      renderTab();
    });
    document.getElementById("planfrom-clear").addEventListener("click", function () {
      setVal("planfrom", "");
      renderTab();
    });
    document.getElementById("planfrom").addEventListener("change", renderTab);
    document.getElementById("plan-print").addEventListener("click", function () { window.print(); });

    submit("job-form", function () {
      return api("PUT", "api/job", {
        id: val("j-id"), customer: val("j-customer"), phone: val("j-phone"),
        address: val("j-address"), zone: val("j-zone"), service: val("j-service"),
        minutes: num("j-minutes") || 0,
        windowFrom: val("j-window-from"), windowTo: val("j-window-to"),
        techId: val("j-tech"), pin: num("j-pin") || 0, notes: val("j-notes")
      }).then(function (job) { return "Saved " + job.customer + "'s call."; });
    });

    submit("tech-form", function () {
      return api("PUT", "api/technician", {
        id: val("t-id"), name: val("t-name"), phone: val("t-phone"),
        startZone: val("t-zone"), shiftFrom: val("t-from"), shiftTo: val("t-to"),
        skills: val("t-skills"), active: true
      }).then(function (tech) { return "Saved " + tech.name + "."; });
    });

    submit("zone-form", function () {
      var within = num("z-within");
      return api("PUT", "api/zone", {
        code: val("z-code"), name: val("z-name"),
        withinMinutes: within === null ? -1 : within, note: val("z-note")
      }).then(function (zone) {
        return zone.withinMinutes < 0
          ? "Saved " + zone.name + " with no within-locality estimate. Calls in it cannot be sequenced until you give one."
          : "Saved " + zone.name + ".";
      });
    });

    submit("travel-form", function () {
      return api("PUT", "api/travel", {
        from: val("v-from"), to: val("v-to"), minutes: num("v-minutes") || 0, setBy: val("v-by")
      }).then(function () { return "Saved your estimate. It is your figure, not a measured drive time."; });
    });

    submit("service-form", function () {
      return api("PUT", "api/service", {
        key: val("s-key"), label: val("s-label"), estimateMinutes: num("s-minutes") || 0
      }).then(function (service) { return "Saved " + service.label + "."; });
    });

    document.getElementById("settings-save").addEventListener("click", function () {
      api("PUT", "api/settings", {
        settings: {
          firm: val("c-firm"),
          windowMinutes: num("c-window") || 0,
          wrapMinutes: num("c-wrap") || 0,
          driftMinutes: num("c-drift") || 0
        },
        day: val("c-day")
      }).then(function () { flash("Settings saved.", "ok"); return refresh(); })
        .catch(function (err) { flash(err.message, "bad"); });
    });

    document.getElementById("settings-reset").addEventListener("click", function () {
      if (!state) { return; }
      setVal("c-window", state.defaults.windowMinutes);
      setVal("c-wrap", state.defaults.wrapMinutes);
      setVal("c-drift", state.defaults.driftMinutes);
      flash("The defaults are in the form. Save them to keep them.", "");
    });

    var themer = document.querySelector("[data-themer]");
    if (themer) {
      var root = document.documentElement;
      var now = function () {
        var set = root.getAttribute("data-theme");
        if (set) { return set; }
        return window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
      };
      var paint = function () {
        var dark = now() === "dark";
        themer.textContent = dark ? "☀ Light" : "☾ Dark";
        themer.setAttribute("aria-label", dark ? "Switch to light theme" : "Switch to dark theme");
      };
      paint();
      themer.addEventListener("click", function () {
        var next = now() === "dark" ? "light" : "dark";
        root.setAttribute("data-theme", next);
        try { localStorage.setItem("omsme-theme", next); } catch (e) { /* private mode */ }
        paint();
      });
    }

    refresh();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }
})();
