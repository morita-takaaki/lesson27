document.addEventListener("DOMContentLoaded", () => {
    fetchProducts();
    fillAddresses("address-select").catch(e=>console.error(e));
    for (const id of ["search-name","sort-price","max-price","stock-only","category-filter"]) {
        document.getElementById(id).addEventListener("input", renderProducts);
    }
});

let allProducts=[];
async function fetchProducts() {
    try {
        allProducts=await shopAPI("/api/products");
        const select=document.getElementById("category-filter");
        for(const c of [...new Set(allProducts.map(p=>p.category).filter(Boolean))].sort())select.add(new Option(c,c));
        const recent=document.getElementById("recent-products");
        for(const id of recentIds()){
            const p=allProducts.find(p=>p.id===id);
            if(p){const li=shopEl("li");li.append(shopLink(p.id,p.name));recent.append(li);}
        }
        if(!recent.children.length)recent.append(shopEl("li","まだありません。"));
        renderProducts();
    } catch(error){document.getElementById("product-list").textContent="商品の取得に失敗しました。";}
}
function renderProducts() {
    const val=id=>document.getElementById(id).value;
    const name=val("search-name").trim().toLocaleLowerCase();
    const max=val("max-price");
    const category=val("category-filter");
    const products=allProducts.filter(p=>p.name.toLocaleLowerCase().includes(name)&&(!max||p.price<=Number(max))&&(!document.getElementById("stock-only").checked||p.stock>0)&&(!category||p.category===category));
    if(val("sort-price")==="asc")products.sort((a,b)=>a.price-b.price);
    if(val("sort-price")==="desc")products.sort((a,b)=>b.price-a.price);
            const listDiv = document.getElementById("product-list");
            listDiv.innerHTML = "";
            if (products.length === 0) {
                listDiv.innerHTML = "<p>該当する商品がありません。</p>";
                return;
            }
            products.forEach(product => {
                const card = document.createElement("div");
                card.className = "product-card";
                const outOfStock = product.stock <= 0;
                card.innerHTML = `
                    ${product.image_url ? `<img class="product-image" src="${product.image_url}" alt="商品画像">` : ""}
                    <div class="product-title">
                        <a href="detail.html?id=${product.id}">${escapeHtml(product.name)}</a>
                    </div>
                    <div class="price">¥${product.price.toLocaleString()}</div>
                    <div>カテゴリ: ${escapeHtml(product.category||"未分類")}</div>
                    <div class="stock">在庫: ${product.stock}個</div>
                    <div class="order-form">
                        <label for="qty-${product.id}">数量:</label>
                        <input type="number" id="qty-${product.id}" value="1" min="1" max="${product.stock}" style="width: 50px;" ${outOfStock ? "disabled" : ""}>
                        <button onclick="orderProduct(${product.id})" ${outOfStock ? "disabled" : ""}>${outOfStock ? "在庫切れ" : "注文する"}</button>
                    </div>
                `;
                listDiv.appendChild(card);
            });

}

function orderProduct(productId) {
    const qtyInput = document.getElementById(`qty-${productId}`);
    const quantity = Number(qtyInput.value);
    if (!Number.isSafeInteger(quantity) || quantity <= 0 || quantity > Number(qtyInput.max)) {
        alert("正当な数量を入力してください。");
        return;
    }
    const payload = {
        product_id: productId,
        quantity: quantity, address_id: addressValue("address-select")
    };
    fetch("/api/orders", {
        method: "POST",
        headers: {
            "Content-Type": "application/json"
        },
        body: JSON.stringify(payload)
    })
    .then(async response => {
        if (!response.ok) {
            const msg = (await response.text()).trim();
            throw new Error(msg || "注文処理に失敗しました。");
        }
        return response.json();
    })
    .then(data => {
        if (!Number.isSafeInteger(data.id) || data.id <= 0) throw new Error("注文IDを取得できませんでした。");
        window.location.href = `payment.html?orders=${data.id}`;
    })
    .catch(error => {
        console.error("Error creating order:", error);
        alert(error.message);
    });
}

function escapeHtml(str) {
    if (!str) return "";
    return str.replace(/[&<>"']/g, function(m) {
        return {
            '&': '&amp;',
            '<': '&lt;',
            '>': '&gt;',
            '"': '&quot;',
            "'": '&#39;'
        }[m];
    });
}