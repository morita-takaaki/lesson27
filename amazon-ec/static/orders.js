"use strict";

function formatPaymentStatus(status) {
    if (status === "exchanged") return "交換先へ決済引継ぎ";
    if (status === "paid") return "決済済み";
    if (status === "refunded") return "返金済み";
    if (status === "refund_failed") return "返金失敗";
    return "未決済";
}

// SQLiteの注文登録日時（UTC）を日本時間の YYYY/MM/DD HH:mm で表示する。
function formatPurchaseDate(value) {
    if (!value) return "－";

    // タイムゾーン情報のないSQLite日時はUTCとして扱う。
    let dateText = String(value).trim().replace(" ", "T");
    if (!/(Z|[+-]\d{2}:?\d{2})$/i.test(dateText)) {
        dateText += "Z";
    }
    const date = new Date(dateText);
    if (Number.isNaN(date.getTime())) return "－";

    const parts = new Intl.DateTimeFormat("ja-JP", {
        timeZone: "Asia/Tokyo",
        year: "numeric",
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
        hourCycle: "h23"
    }).formatToParts(date);
    const get = type => parts.find(part => part.type === type).value;
    return `${get("year").padStart(4, "0")}/${get("month")}/${get("day")} ${get("hour")}:${get("minute")}`;
}

async function loadOrders() {
    const tbody = document.getElementById("order-items");
    try {
        const me = await fetch("/api/me");
        if (!me.ok) {
            tbody.innerHTML = '<tr><td colspan="12">自分の注文履歴を見るにはログインしてください。<a href="login.html">ログイン</a></td></tr>';
            return;
        }
        const response = await fetch("/api/orders");
        if (!response.ok) throw new Error("注文履歴の取得に失敗しました。");
        const allOrders = await response.json();
        const select=document.getElementById("order-status");
        const previous=select.value;
        select.replaceChildren(new Option("すべて",""));
        for(const status of [...new Set(allOrders.map(o=>o.shipping_status))])select.add(new Option(status,status));
        select.value=previous;
        const name=document.getElementById("order-search").value.trim().toLocaleLowerCase();
        const date=document.getElementById("order-date").value.replaceAll("-","/");
        const orders=allOrders.filter(o=>o.product_name.toLocaleLowerCase().includes(name)&&(!date||formatPurchaseDate(o.created_at).startsWith(date))&&(!select.value||o.shipping_status===select.value));
        tbody.textContent = "";
        if (!orders.length) {
            tbody.innerHTML = '<tr><td colspan="12">該当する注文履歴はありません。</td></tr>';
            return;
        }
        for (const item of orders) {
            const row = document.createElement("tr");
            const values = [
                String(item.group_id),
                formatPurchaseDate(item.created_at),
                item.product_name,
                `¥${item.price.toLocaleString()}`,
                String(item.quantity),
                `¥${(item.price * item.quantity).toLocaleString()}`,
                formatPaymentStatus(item.payment_status),
                item.shipping_status,
                item.address||"未指定",
                [item.carrier,item.tracking].filter(Boolean).join(" / ")||"－",
                item.payment_status==="unpaid"?"－":`¥${item.paid_amount.toLocaleString()}${item.coupon?" ("+item.coupon+")":""}`
            ];
            for (const value of values) {
                const cell = document.createElement("td");
                cell.textContent = value;
                row.appendChild(cell);
            }

            const actionCell = document.createElement("td");
            if (item.shipping_status === "受付") {
                if (item.payment_status === "unpaid") {
                    const payBtn = document.createElement("button");
                    payBtn.type = "button";
                    payBtn.textContent = "決済する";
                    payBtn.addEventListener("click", () => {
                        window.location.href = `payment.html?orders=${item.id}`;
                    });
                    actionCell.appendChild(payBtn);
                    actionCell.append(" ");
                }

                const cancelBtn = document.createElement("button");
                cancelBtn.type = "button";
                cancelBtn.textContent = "キャンセル";
                cancelBtn.addEventListener("click", () => handleOrderAction(
                    "/api/orders/cancel",
                    item.id,
                    `注文番号 ${item.group_id} の「${item.product_name}」をキャンセルしますか？`,
                    cancelBtn
                ));
                actionCell.appendChild(cancelBtn);
            } else if (["発送済み","配達済み"].includes(item.shipping_status) && item.payment_status === "paid") {
                const returnBtn = document.createElement("button");
                returnBtn.type = "button";
                returnBtn.textContent = "返品申請";
                returnBtn.addEventListener("click", () => handleOrderAction(
                    "/api/orders/return",
                    item.id,
                    `注文番号 ${item.group_id} の「${item.product_name}」の返品を申請しますか？`,
                    returnBtn
                ));
                actionCell.appendChild(returnBtn);
                const exchange=shopEl("button","交換申請");exchange.type="button";exchange.onclick=()=>chooseExchange(item,exchange);actionCell.append(exchange);
            } else {
                actionCell.textContent = "－";
            }
            if(item.payment_status==="paid"){
                const receipt=shopEl("a","模擬領収書");receipt.href="receipt.html?id="+item.id;
                actionCell.append(" ",receipt);
            }
            row.appendChild(actionCell);
            tbody.appendChild(row);
        }
    } catch (error) {
        console.error(error);
        tbody.innerHTML = '<tr><td colspan="12">注文履歴の取得に失敗しました。</td></tr>';
    }
}

async function handleOrderAction(endpoint, orderId, confirmMsg, button) {
    if (!confirm(confirmMsg)) return;
    button.disabled = true;
    try {
        const res = await fetch(endpoint, {
            method: "POST",
            credentials: "same-origin",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ order_id: orderId })
        });
        if (!res.ok) {
            throw new Error((await res.text()).trim() || "操作に失敗しました。");
        }
        const data = await res.json();
        alert(data.message || "処理が完了しました。");
        await loadOrders();
    } catch (err) {
        alert(err.message);
        await loadOrders();
    }
}

async function chooseExchange(item,button){
    button.disabled=true;
    try{
        const candidates=(await shopAPI("/api/products")).filter(p=>p.id!==item.product_id&&p.stock>=item.quantity);
        if(!candidates.length){alert("交換可能な商品がありません");return;}
        const target=prompt("交換先の商品IDを入力（差額精算なし・同数量）\n"+candidates.map(p=>p.id+"："+p.name).join("\n"));
        if(target===null)return;
        const id=Number(target);if(!candidates.some(p=>p.id===id)){alert("商品IDが不正です");return;}
        await shopAPI("/api/orders/exchange","POST",{order_id:item.id,product_id:id});await loadOrders();
    }catch(e){alert(e.message);}finally{button.disabled=false;}
}
document.addEventListener("DOMContentLoaded",()=>{
    loadOrders();
    for(const id of ["order-search","order-date","order-status"])document.getElementById(id).addEventListener("change",loadOrders);
});