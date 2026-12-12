"use strict";
const byId = id => document.getElementById(id);

async function api(path, options = {}) {
    const res = await fetch(path, { credentials: "same-origin", cache: "no-store", ...options });
    if (!res.ok) throw new Error((await res.text()).trim() || `HTTP ${res.status}`);
    return res.json();
}

function formatPayment(status) {
    if (status === "exchanged") return "交換先へ決済引継ぎ";
    if (status === "paid") return "決済済み";
    if (status === "refunded") return "返金済み";
    if (status === "refund_failed") return "返金失敗";
    return "未決済";
}

async function load() {
    const orders = await api("/api/admin/shipments");
    const tbody = byId("shipments");
    tbody.replaceChildren();
    for (const order of orders) {
        const tr = document.createElement("tr");
        for (const value of [
            order.id,
            order.group_id,
            order.product_name,
            order.quantity,
            order.created_at,
            formatPayment(order.payment_status),
            order.shipping_status,order.address||"未指定",[order.carrier,order.tracking].filter(Boolean).join(" / ")||"－",order.exchange_target||"－"
        ]) {
            const td = document.createElement("td");
            td.textContent = String(value);
            tr.appendChild(td);
        }
        const td = document.createElement("td");
        if (order.payment_status === "paid" && order.shipping_status === "受付") {
            // 配送業者・追跡番号は任意。両方空欄でも発送できる。
            // 入力ダイアログのキャンセルで発送処理が中断されないよう、
            // 追跡情報列に入力欄を直接表示する。
            const trackingCell = tr.children[8];
            trackingCell.replaceChildren();
            const carrier = document.createElement("input");
            carrier.type = "text";
            carrier.placeholder = "配送業者（任意）";
            carrier.setAttribute("aria-label", "配送業者");
            carrier.maxLength = 60;
            carrier.style.width = "130px";
            carrier.style.maxWidth = "100%";
            carrier.value = order.carrier || "";

            const tracking = document.createElement("input");
            tracking.type = "text";
            tracking.placeholder = "追跡番号（任意）";
            tracking.setAttribute("aria-label", "追跡番号");
            tracking.maxLength = 60;
            tracking.style.width = "130px";
            tracking.style.maxWidth = "100%";
            tracking.value = order.tracking || "";

            trackingCell.append(carrier, document.createElement("br"), tracking);

            const btn = document.createElement("button");
            btn.type = "button";
            btn.textContent = "発送済みにする";

            const feedback = document.createElement("p");
            feedback.style.margin = "4px 0 0";
            feedback.style.color = "#b00020";
            feedback.setAttribute("role", "status");

            btn.addEventListener("click", async () => {
                const carrierValue = carrier.value.trim();
                const trackingValue = tracking.value.trim();
                feedback.textContent = "";

                // 片方だけ入力したときは、入力するか両方を空欄にするよう案内する。
                if (Boolean(carrierValue) !== Boolean(trackingValue)) {
                    feedback.textContent = "配送業者と追跡番号は両方入力するか、両方空欄にしてください。";
                    byId("message").textContent = feedback.textContent;
                    return;
                }

                btn.disabled = true;
                btn.textContent = "発送処理中…";
                carrier.disabled = true;
                tracking.disabled = true;
                byId("message").textContent = "発送処理中…";

                try {
                    const result = await api("/api/admin/shipments/dispatch", {
                        method: "POST",
                        headers: { "Content-Type": "application/json" },
                        body: JSON.stringify({
                            order_id: order.id,
                            carrier: carrierValue,
                            tracking: trackingValue
                        })
                    });
                    // DB更新に成功してから表示を更新する。失敗時には発送済みにしない。
                    if (result.shipping_status !== "発送済み") {
                        throw new Error("発送結果を確認できませんでした。一覧を更新してください。");
                    }
                    tr.children[6].textContent = "発送済み";
                    btn.textContent = "発送済み";
                    trackingCell.textContent = [carrierValue, trackingValue].filter(Boolean).join(" / ") || "－";

                    try {
                        await load();
                        byId("message").textContent = "発送済みに更新しました。";
                    } catch (e) {
                        byId("message").textContent = "発送済みに更新しましたが、一覧の再取得に失敗しました。［一覧を更新］を押してください。";
                    }
                } catch (e) {
                    feedback.textContent = "発送できませんでした：" + e.message;
                    byId("message").textContent = feedback.textContent;
                    btn.disabled = false;
                    btn.textContent = "発送済みにする";
                    carrier.disabled = false;
                    tracking.disabled = false;
                }
            });

            td.append(btn, feedback);
        } else if(order.shipping_status==="発送済み"&&order.payment_status==="paid"){
            const btn=document.createElement("button");btn.textContent="配達済みにする";btn.onclick=async()=>{
                const carrier=prompt("配送業者",order.carrier||"");if(carrier===null)return;
                const tracking=prompt("追跡番号",order.tracking||"");if(tracking===null)return;
                btn.disabled=true;try{await api("/api/admin/shipments/delivered",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({order_id:order.id,carrier,tracking})});await load();}catch(e){alert(e.message);btn.disabled=false;}
            };td.append(btn);
        } else if(order.shipping_status==="交換申請中"){
            for(const approve of [true,false]){
                const btn=document.createElement("button");btn.textContent=approve?"交換承認":"交換却下";
                btn.onclick=async()=>{if(!confirm(btn.textContent+"しますか？"))return;btn.disabled=true;
                    try{await api("/api/admin/exchanges",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({order_id:order.id,approve})});await load();}
                    catch(e){alert(e.message);btn.disabled=false;}
                };td.append(btn);
            }
        } else if (order.shipping_status === "返品申請中") {
            const approveBtn = document.createElement("button");
            approveBtn.type = "button";
            approveBtn.textContent = "返品承認・返金";

            const rejectBtn = document.createElement("button");
            rejectBtn.type = "button";
            rejectBtn.textContent = "返品却下";

            const failBtn = document.createElement("button");
            failBtn.type = "button";
            failBtn.textContent = "返金失敗記録";

            const disableAll = () => {
                approveBtn.disabled = true;
                rejectBtn.disabled = true;
                failBtn.disabled = true;
            };

            approveBtn.addEventListener("click", async () => {
                if (!confirm(`注文 ${order.id} の返品を承認し、在庫戻しと模擬返金を行いますか？`)) return;
                disableAll();
                try {
                    await api("/api/admin/returns/approve", {
                        method: "POST",
                        headers: { "Content-Type": "application/json" },
                        body: JSON.stringify({ order_id: order.id })
                    });
                    await load();
                    byId("message").textContent = "返品を承認し、在庫戻しと模擬返金を完了しました。";
                } catch (e) {
                    byId("message").textContent = e.message;
                    await load().catch(() => {});
                }
            });

            rejectBtn.addEventListener("click", async () => {
                if (!confirm(`注文 ${order.id} の返品申請を却下しますか？（在庫・決済は変更されません）`)) return;
                disableAll();
                try {
                    await api("/api/admin/returns/reject", {
                        method: "POST",
                        headers: { "Content-Type": "application/json" },
                        body: JSON.stringify({ order_id: order.id })
                    });
                    await load();
                    byId("message").textContent = "返品申請を却下（返品却下）しました。";
                } catch (e) {
                    byId("message").textContent = e.message;
                    await load().catch(() => {});
                }
            });

            failBtn.addEventListener("click", async () => {
                if (!confirm(`注文 ${order.id} に返金失敗（refund_failed）を記録しますか？`)) return;
                disableAll();
                try {
                    await api("/api/admin/returns/refund-fail", {
                        method: "POST",
                        headers: { "Content-Type": "application/json" },
                        body: JSON.stringify({ order_id: order.id })
                    });
                    await load();
                    byId("message").textContent = "返金失敗（refund_failed）を記録しました。";
                } catch (e) {
                    byId("message").textContent = e.message;
                    await load().catch(() => {});
                }
            });

            td.appendChild(approveBtn);
            td.append(" ");
            td.appendChild(rejectBtn);
            td.append(" ");
            td.appendChild(failBtn);
        } else {
            td.textContent = "－";
        }
        tr.appendChild(td);
        tbody.appendChild(tr);
    }
}

async function init() {
    try {
        const me = await api("/api/me");
        if (!me.is_admin) throw new Error("管理者権限がありません");
        byId("panel").hidden = false;
        byId("message").textContent = `管理者：${me.username}`;
        await load();
    } catch (e) {
        byId("message").textContent = e.message;
    }
}

byId("reload").addEventListener("click", () => load().catch(e => byId("message").textContent = e.message));
init();