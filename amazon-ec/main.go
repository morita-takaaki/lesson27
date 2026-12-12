package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "golang.org/x/image/webp"
	"golang.org/x/term"

	_ "modernc.org/sqlite"
)

type Product struct {
	ID            int    `json:"id"`
	Name          string `json:"name"`
	Price         int    `json:"price"`
	Stock         int    `json:"stock"`
	ImageFilename string `json:"image_filename"`
	ImageURL      string `json:"image_url"`
	IsActive      int    `json:"is_active"`
	Description   string `json:"description"`
	Category      string `json:"category"`
	Image2        string `json:"image2"`
	Image3        string `json:"image3"`
}

type OrderRequest struct {
	ProductID int   `json:"product_id"`
	AddressID int64 `json:"address_id"`
	Quantity  int   `json:"quantity"`
}

type OrderResponse struct {
	ID             int    `json:"id"`
	ProductName    string `json:"product_name"`
	Price          int    `json:"price"`
	Quantity       int    `json:"quantity"`
	CreatedAt      string `json:"created_at"`
	ShippingStatus string `json:"shipping_status"`
	PaymentStatus  string `json:"payment_status"`
	GroupID        int64  `json:"group_id"`
	ProductID      int    `json:"product_id"`
	Address        string `json:"address"`
	Carrier        string `json:"carrier"`
	Tracking       string `json:"tracking"`
	PaidAmount     int64  `json:"paid_amount"`
	Coupon         string `json:"coupon"`
}

type PaymentRequest struct {
	OrderIDs []int  `json:"order_ids"`
	Method   string `json:"method"`
	Coupon   string `json:"coupon"`
}

var db *sql.DB

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--set-admin" {
		setAdminCommand()
		return
	}
	var err error
	db, err = sql.Open("sqlite", "./ec.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	initDB()

	registerExtraRoutes()
	// APIルーティング
	http.HandleFunc("/api/products", getProductsHandler)
	http.HandleFunc("/api/product", getProductDetailHandler)
	http.HandleFunc("/api/orders", ordersHandler)
	http.HandleFunc("/api/orders/cancel", cancelOrderHandler)
	http.HandleFunc("/api/orders/return", returnOrderHandler)
	http.HandleFunc("/api/payments", createPaymentHandler)
	http.HandleFunc("/api/register", registerHandler)
	http.HandleFunc("/api/login", loginHandler)
	http.HandleFunc("/api/me", meHandler)
	http.HandleFunc("/api/logout", logoutHandler)
	http.HandleFunc("/api/admin/products", adminProductsHandler)
	http.HandleFunc("/api/admin/product", adminProductHandler)
	http.HandleFunc("/api/admin/upload", adminUploadHandler)
	http.HandleFunc("/api/admin/shipments", adminShipmentsHandler)
	http.HandleFunc("/api/admin/shipments/dispatch", adminDispatchHandler)
	http.HandleFunc("/api/admin/returns/approve", adminApproveReturnHandler)
	http.HandleFunc("/api/admin/returns/reject", adminRejectReturnHandler)
	http.HandleFunc("/api/admin/returns/refund-fail", adminRefundFailHandler)
	http.HandleFunc("/uploads/", http.StripPrefix("/uploads/", http.FileServer(http.Dir("./static/uploads"))).ServeHTTP)

	// 静的ファイルサーバー
	fs := http.FileServer(http.Dir("./static"))
	http.Handle("/", fs)

	httpPort := normalizePort(os.Getenv("HTTP_PORT"), ":8080")
	httpsPort := normalizePort(os.Getenv("HTTPS_PORT"), ":8443")
	certFile := "cert.pem"
	keyFile := "key.pem"

	// 証明書・秘密鍵の準備（未存在時は自動生成、EC2上でIPが変わっていれば自動再生成、片方欠損時はエラー終了）
	if err := ensureTLSCertificates(certFile, keyFile); err != nil {
		log.Fatalf("[TLS起動エラー] 証明書ファイル(%s)または秘密鍵ファイル(%s)の準備に失敗しました: %v\n"+
			"手動作成例: openssl req -x509 -newkey rsa:2048 -nodes -keyout key.pem -out cert.pem -days 365 -subj \"/CN=localhost\" -addext \"subjectAltName=DNS:localhost,IP:127.0.0.1\"",
			certFile, keyFile, err)
	}

	// すべてのレスポンスにセキュリティヘッダを付与
	securedHandler := securityHeadersMiddleware(http.DefaultServeMux)

	// HTTPサーバー（すべてのHTTPリクエストをHTTPSのURLへ307リダイレクト）
	redirectHandler := securityHeadersMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetURL := buildHTTPSRedirectURL(r, httpsPort)
		http.Redirect(w, r, targetURL, http.StatusTemporaryRedirect)
	}))

	go func() {
		fmt.Printf("HTTP redirect server listening on http://0.0.0.0%s -> https://...%s\n", httpPort, httpsPort)
		if err := http.ListenAndServe(httpPort, redirectHandler); err != nil {
			log.Fatalf("HTTPリダイレクトサーバー起動失敗 (%s): %v", httpPort, err)
		}
	}()

	// HTTPSサーバー起動
	httpsServer := &http.Server{
		Addr:    httpsPort,
		Handler: securedHandler,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
	}

	fmt.Printf("HTTPS server starting on https://localhost%s ...\n", httpsPort)
	if err := httpsServer.ListenAndServeTLS(certFile, keyFile); err != nil {
		log.Fatalf("HTTPSサーバー起動失敗 (%s): %v", httpsPort, err)
	}
}

// ポート環境変数を ":8443" 形式に正規化する
func normalizePort(envVal, defaultPort string) string {
	v := strings.TrimSpace(envVal)
	if v == "" {
		return defaultPort
	}
	if !strings.HasPrefix(v, ":") {
		return ":" + v
	}
	return v
}

// 全レスポンスに X-Content-Type-Options と X-Frame-Options を付与するミドルウェア
func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// HTTPリクエストのHostヘッダとHTTPS_PORTからリダイレクト先HTTPS URLを組み立てる
func buildHTTPSRedirectURL(r *http.Request, httpsPort string) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" {
		host = "localhost"
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	targetHost := host
	if httpsPort != ":443" {
		targetHost = host + httpsPort
	}
	u := url.URL{
		Scheme:   "https",
		Host:     targetHost,
		Path:     r.URL.Path,
		RawQuery: r.URL.RawQuery,
	}
	return u.String()
}

// 証明書の存在確認・EC2 IP一致確認・自動生成を行う
func ensureTLSCertificates(certFile, keyFile string) error {
	_, certErr := os.Stat(certFile)
	_, keyErr := os.Stat(keyFile)

	certExists := certErr == nil
	keyExists := keyErr == nil

	if certExists != keyExists {
		return fmt.Errorf("片方のファイルのみ存在します (cert.pem=%v, key.pem=%v)。不整合を防ぐため両方揃えるか、両方削除してから再起動してください", certExists, keyExists)
	}

	ec2IP := detectEC2PublicIP()

	if certExists && keyExists {
		if ec2IP != nil && !certContainsIP(certFile, ec2IP) {
			log.Printf("[TLS情報] EC2のパブリックIPv4が %s に変更されたため、自己署名証明書を自動再生成します...", ec2IP.String())
			return generateSelfSignedCert(certFile, keyFile, ec2IP)
		}
		return nil
	}

	log.Printf("[TLS情報] %s と %s が見つからないため、開発用自己署名証明書を自動生成します...", certFile, keyFile)
	if err := generateSelfSignedCert(certFile, keyFile, ec2IP); err != nil {
		return err
	}
	log.Printf("[TLS情報] 開発用自己署名証明書 (%s, %s) を生成しました。", certFile, keyFile)
	return nil
}

// 既存のcert.pemのSANに指定IPが含まれているか検証する
func certContainsIP(certFile string, targetIP net.IP) bool {
	pemData, err := os.ReadFile(certFile)
	if err != nil {
		return false
	}
	block, _ := pem.Decode(pemData)
	if block == nil {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}
	for _, ip := range cert.IPAddresses {
		if ip.Equal(targetIP) {
			return true
		}
	}
	return false
}

// 開発用自己署名証明書（ECDSA P-256 / SAN: localhost, 127.0.0.1, ::1, およびEC2パブリックIPv4）を生成する
func generateSelfSignedCert(certFile, keyFile string, ec2IP net.IP) error {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("秘密鍵生成失敗: %w", err)
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return fmt.Errorf("シリアル番号生成失敗: %w", err)
	}

	cn := "localhost"
	ipAddrs := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	if ec2IP != nil {
		cn = ec2IP.String()
		ipAddrs = append(ipAddrs, ec2IP)
	}

	template := x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			CommonName:   cn,
			Organization: []string{"EC Site Development"},
		},
		NotBefore:             time.Now().Add(-5 * time.Minute),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           ipAddrs,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	if err != nil {
		return fmt.Errorf("証明書署名失敗: %w", err)
	}

	certOut, err := os.OpenFile(certFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return fmt.Errorf("cert.pem書き込み失敗: %w", err)
	}
	if err := pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: derBytes}); err != nil {
		certOut.Close()
		return fmt.Errorf("cert.pemエンコード失敗: %w", err)
	}
	if err := certOut.Close(); err != nil {
		return err
	}

	privBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return fmt.Errorf("秘密鍵シリアライズ失敗: %w", err)
	}
	keyOut, err := os.OpenFile(keyFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("key.pem書き込み失敗: %w", err)
	}
	if err := pem.Encode(keyOut, &pem.Block{Type: "EC PRIVATE KEY", Bytes: privBytes}); err != nil {
		keyOut.Close()
		return fmt.Errorf("key.pemエンコード失敗: %w", err)
	}
	return keyOut.Close()
}

// AWS EC2上の場合のみIMDSv2経由でパブリックIPv4を取得する（ローカルPCでは即タイムアウトしてnilを返す）
func detectEC2PublicIP() net.IP {
	client := &http.Client{Timeout: 300 * time.Millisecond}
	tokenReq, err := http.NewRequest(http.MethodPut, "http://169.254.169.254/latest/api/token", nil)
	if err != nil {
		return nil
	}
	tokenReq.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "60")
	tokenResp, err := client.Do(tokenReq)
	if err != nil {
		return nil
	}
	defer tokenResp.Body.Close()
	tokenBytes, err := io.ReadAll(io.LimitReader(tokenResp.Body, 256))
	if err != nil || len(tokenBytes) == 0 {
		return nil
	}

	ipReq, err := http.NewRequest(http.MethodGet, "http://169.254.169.254/latest/meta-data/public-ipv4", nil)
	if err != nil {
		return nil
	}
	ipReq.Header.Set("X-aws-ec2-metadata-token", string(tokenBytes))
	ipResp, err := client.Do(ipReq)
	if err != nil {
		return nil
	}
	defer ipResp.Body.Close()
	ipBytes, err := io.ReadAll(io.LimitReader(ipResp.Body, 64))
	if err != nil {
		return nil
	}
	return net.ParseIP(strings.TrimSpace(string(ipBytes)))
}

func initDB() {
	createProductsTable := `
	CREATE TABLE IF NOT EXISTS products (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		price INTEGER NOT NULL
	);`
	_, err := db.Exec(createProductsTable)
	if err != nil {
		log.Fatal("Failed to create products table:", err)
	}

	createOrdersTable := `
	CREATE TABLE IF NOT EXISTS orders (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		product_id INTEGER NOT NULL,
		quantity INTEGER NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);`
	_, err = db.Exec(createOrdersTable)
	if err != nil {
		log.Fatal("Failed to create orders table:", err)
	}

	createPaymentsTable := `
	CREATE TABLE IF NOT EXISTS payments (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
        order_id INTEGER NOT NULL,
		amount INTEGER NOT NULL,
		method TEXT NOT NULL,
		status TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);`
	_, err = db.Exec(createPaymentsTable)
	if err != nil {
		log.Fatal("Failed to create payments table:", err)
	}

	// 既存データを保持し、顧客用のテーブルと列だけを追加する。
	for _, query := range []string{
		`CREATE TABLE IF NOT EXISTS users (id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT UNIQUE NOT NULL, password_hash TEXT NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS sessions (token TEXT PRIMARY KEY, user_id INTEGER NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
	} {
		if _, err := db.Exec(query); err != nil {
			log.Fatal("顧客テーブル作成失敗: ", err)
		}
	}
	var userIDColumns int
	if err := db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('orders') WHERE name = 'user_id'").Scan(&userIDColumns); err != nil {
		log.Fatal(err)
	}
	if userIDColumns == 0 {
		if _, err := db.Exec("ALTER TABLE orders ADD COLUMN user_id INTEGER"); err != nil {
			log.Fatal("注文テーブル移行失敗: ", err)
		}
	}
	// 第22回: 既存データを消さずに商品・管理者列を追加する。
	for _, col := range []struct{ table, name, definition string }{
		{"products", "stock", "INTEGER NOT NULL DEFAULT 0"},
		{"products", "image_filename", "TEXT"},
		{"products", "is_active", "INTEGER NOT NULL DEFAULT 1"},
		{"users", "is_admin", "INTEGER NOT NULL DEFAULT 0"},
	} {
		var exists int
		if err := db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('"+col.table+"') WHERE name = ?", col.name).Scan(&exists); err != nil {
			log.Fatal(err)
		}
		if exists == 0 {
			if _, err := db.Exec("ALTER TABLE " + col.table + " ADD COLUMN " + col.name + " " + col.definition); err != nil {
				log.Fatal("移行失敗: ", err)
			}
		}
	}
	// 第23回: 既存注文を保持したまま配送状態列を追加する。
	var shippingColumn int
	if err := db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('orders') WHERE name = ?", "shipping_status").Scan(&shippingColumn); err != nil {
		log.Fatal(err)
	}
	if shippingColumn == 0 {
		if _, err := db.Exec("ALTER TABLE orders ADD COLUMN shipping_status TEXT NOT NULL DEFAULT '受付'"); err != nil {
			log.Fatal("配送列移行失敗: ", err)
		}
	}
	// 古いpaymentsテーブルを自動削除・変更しない。
	var columnCount int
	if err := db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('payments') WHERE name = 'order_id'").Scan(&columnCount); err != nil || columnCount != 1 {
		log.Fatal("paymentsテーブルにorder_idがありません。ec.dbをバックアップし、移行手順を確認してください")
	}
	var count int
	err = db.QueryRow("SELECT COUNT(*) FROM products").Scan(&count)
	if err == nil && count == 0 {
		insertQuery := `INSERT INTO products (name, price, stock) VALUES 
			('ノートパソコン', 120000, 10),
			('ワイヤレスマウス', 3500, 10),
			('USBメモリ 64GB', 1200, 10);`
		_, err = db.Exec(insertQuery)
		if err != nil {
			log.Println("Failed to insert initial products:", err)
		} else {
			log.Println("Initial products inserted successfully.")
		}
	}
	initExtraDB()
}

func getProductsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rows, err := db.Query("SELECT id, name, price, stock, COALESCE(image_filename, ''), is_active, description, category, image2, image3 FROM products WHERE is_active=1")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	products := []Product{}
	for rows.Next() {
		var p Product
		if err := rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock, &p.ImageFilename, &p.IsActive, &p.Description, &p.Category, &p.Image2, &p.Image3); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		p.ImageURL = productImageURL(p.ImageFilename)
		products = append(products, p)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(products)
}

func getProductDetailHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	idStr := r.URL.Query().Get("id")
	if idStr == "" {
		http.Error(w, "Missing id parameter", http.StatusBadRequest)
		return
	}
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		http.Error(w, "Invalid id parameter", http.StatusBadRequest)
		return
	}

	var p Product
	err = db.QueryRow("SELECT id, name, price, stock, COALESCE(image_filename, ''), is_active, description, category, image2, image3 FROM products WHERE id = ? AND is_active=1", id).Scan(&p.ID, &p.Name, &p.Price, &p.Stock, &p.ImageFilename, &p.IsActive, &p.Description, &p.Category, &p.Image2, &p.Image3)
	if err != nil {
		if err == sql.ErrNoRows {
			http.Error(w, "Product not found", http.StatusNotFound)
		} else {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	p.ImageURL = productImageURL(p.ImageFilename)
	json.NewEncoder(w).Encode(p)
}

func ordersHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		createOrderHandler(w, r)
	case http.MethodGet:
		getOrdersHandler(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func createOrderHandler(w http.ResponseWriter, r *http.Request) {
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	var req OrderRequest
	if !decodeExtra(w, r, &req) {
		return
	}
	group, ids, err := placeOrders(uid, []OrderRequest{req}, req.AddressID, false)
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	writeJSON(w, 201, map[string]interface{}{"id": ids[0], "group_id": group, "message": "注文しました"})
}

func getOrdersHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	rows, err := db.Query(`SELECT orders.id, products.name, orders.unit_price, orders.quantity, orders.created_at, orders.shipping_status,
 COALESCE((SELECT status FROM payments WHERE payments.order_id = orders.id ORDER BY id DESC LIMIT 1), 'unpaid'),
 orders.group_id,orders.product_id,orders.address_snapshot,orders.carrier,orders.tracking,
 COALESCE((SELECT amount FROM payments WHERE payments.order_id=orders.id ORDER BY id DESC LIMIT 1),0),
 COALESCE((SELECT coupon FROM payments WHERE payments.order_id=orders.id ORDER BY id DESC LIMIT 1),'')
 FROM orders JOIN products ON orders.product_id = products.id
 WHERE orders.user_id = ? ORDER BY orders.group_id DESC, orders.id DESC`, userID)
	if err != nil {
		http.Error(w, "注文履歴取得失敗", 500)
		return
	}
	defer rows.Close()
	orders := []OrderResponse{}
	for rows.Next() {
		var o OrderResponse
		if err := rows.Scan(&o.ID, &o.ProductName, &o.Price, &o.Quantity, &o.CreatedAt, &o.ShippingStatus, &o.PaymentStatus, &o.GroupID, &o.ProductID, &o.Address, &o.Carrier, &o.Tracking, &o.PaidAmount, &o.Coupon); err != nil {
			http.Error(w, "注文履歴取得失敗", 500)
			return
		}
		orders = append(orders, o)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "注文履歴取得失敗", 500)
		return
	}
	writeJSON(w, http.StatusOK, orders)
}

func createPaymentHandler(w http.ResponseWriter, r *http.Request) { paymentExtra(w, r, false) }

// Cookieからセッションを検証する。ログインしていない場合はfalse。
func currentUserID(r *http.Request) (int64, bool) {
	cookie, err := r.Cookie("session_id")
	if err != nil || cookie.Value == "" {
		return 0, false
	}
	var id int64
	err = db.QueryRow("SELECT user_id FROM sessions WHERE token = ?", cookie.Value).Scan(&id)
	return id, err == nil
}

func registerHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, "Invalid JSON", 400)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || len(req.Password) < 8 || len([]byte(req.Password)) > 72 {
		http.Error(w, "ユーザー名と8～72バイトのパスワードを入力してください", 400)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "登録処理失敗", 500)
		return
	}
	_, err = db.Exec("INSERT INTO users (username, password_hash) VALUES (?, ?)", req.Username, string(hash))
	if err != nil {
		http.Error(w, "ユーザー名が使用できません", 409)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"message": "会員登録しました"})
}

func loginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, "Invalid JSON", 400)
		return
	}
	var id int64
	var hash string
	err := db.QueryRow("SELECT id, password_hash FROM users WHERE username = ?", strings.TrimSpace(req.Username)).Scan(&id, &hash)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		http.Error(w, "ユーザー名またはパスワードが違います", 401)
		return
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		http.Error(w, "セッション作成失敗", 500)
		return
	}
	token := hex.EncodeToString(random)
	if _, err := db.Exec("INSERT INTO sessions (token, user_id) VALUES (?, ?)", token, id); err != nil {
		http.Error(w, "セッション保存失敗", 500)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "session_id", Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "ログインしました"})
}

func meHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}
	id, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインしていません", 401)
		return
	}
	var username string
	if err := db.QueryRow("SELECT username FROM users WHERE id = ?", id).Scan(&username); err != nil {
		http.Error(w, "ユーザーが見つかりません", 401)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	var isAdmin int
	if err := db.QueryRow("SELECT is_admin FROM users WHERE id=?", id).Scan(&isAdmin); err != nil {
		http.Error(w, "認証エラー", 401)
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"id": id, "username": username, "is_admin": isAdmin == 1})
}

func logoutHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if cookie, err := r.Cookie("session_id"); err == nil {
		db.Exec("DELETE FROM sessions WHERE token = ?", cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "ログアウトしました"})
}

// ===== 第22回 商品管理 =====
func productImageURL(filename string) string {
	if filename == "" {
		return ""
	}
	return "/uploads/" + url.PathEscape(filename)
}
func verifySameOrigin(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		origin := r.Header.Get("Origin")
		if origin == "" {
			http.Error(w, "Originヘッダーが必要です", 403)
			return false
		}
		u, err := url.Parse(origin)
		if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
			http.Error(w, "Originが一致しません", 403)
			return false
		}
	}
	return true
}
func requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	id, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return false
	}
	var admin int
	if err := db.QueryRow("SELECT is_admin FROM users WHERE id=?", id).Scan(&admin); err != nil || admin != 1 {
		http.Error(w, "管理者専用です", http.StatusForbidden)
		return false
	}
	// 管理操作はCookieを使うため、同一Originからの要求のみ許可する。
	return verifySameOrigin(w, r)
}
func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func adminProductsHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		rows, err := db.Query("SELECT id,name,price,stock,COALESCE(image_filename,''),is_active,description,category,image2,image3 FROM products ORDER BY id DESC")
		if err != nil {
			http.Error(w, "取得失敗", 500)
			return
		}
		defer rows.Close()
		products := []Product{}
		for rows.Next() {
			var p Product
			if err := rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock, &p.ImageFilename, &p.IsActive, &p.Description, &p.Category, &p.Image2, &p.Image3); err != nil {
				http.Error(w, "取得失敗", 500)
				return
			}
			p.ImageURL = productImageURL(p.ImageFilename)
			products = append(products, p)
		}
		writeJSON(w, 200, products)
	case http.MethodPost:
		var v struct {
			Name          string `json:"name"`
			Price         int    `json:"price"`
			Stock         int    `json:"stock"`
			ImageFilename string `json:"image_filename"`
			Description   string `json:"description"`
			Category      string `json:"category"`
			Image2        string `json:"image2"`
			Image3        string `json:"image3"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&v); err != nil {
			http.Error(w, "入力形式が不正です", 400)
			return
		}
		v.Name = strings.TrimSpace(v.Name)
		if !validProduct(v.Name, v.Price, v.Stock, v.ImageFilename) || !validProduct(v.Name, v.Price, v.Stock, v.Image2) || !validProduct(v.Name, v.Price, v.Stock, v.Image3) || len(v.Description) > 6000 || len(v.Category) > 200 {
			http.Error(w, "商品情報が不正です", 400)
			return
		}
		res, err := db.Exec("INSERT INTO products(name,price,stock,image_filename,is_active,description,category,image2,image3) VALUES(?,?,?,?,1,?,?,?,?)", v.Name, v.Price, v.Stock, nullableFilename(v.ImageFilename), v.Description, strings.TrimSpace(v.Category), v.Image2, v.Image3)
		if err != nil {
			http.Error(w, "登録失敗", 500)
			return
		}
		id, _ := res.LastInsertId()
		writeJSON(w, 201, map[string]interface{}{"id": id})
	default:
		http.Error(w, "Method not allowed", 405)
	}
}
func nullableFilename(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}
func validProduct(name string, price, stock int, filename string) bool {
	if name == "" || len([]byte(name)) > 200 || price < 0 || price > 1000000000 || stock < 0 || stock > 1000000000 {
		return false
	}
	if filename != "" {
		if filepath.Base(filename) != filename || strings.ContainsAny(filename, "/\\") {
			return false
		}
		if strings.HasSuffix(filename, ".webp") {
			if len(filename) != 37 {
				return false
			}
		} else if len(filename) != 36 {
			return false
		}
		if !strings.HasSuffix(filename, ".jpg") && !strings.HasSuffix(filename, ".png") && !strings.HasSuffix(filename, ".webp") {
			return false
		}
		if _, err := hex.DecodeString(filename[:32]); err != nil {
			return false
		}
	}
	return true
}
func adminProductHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	if err != nil || id <= 0 {
		http.Error(w, "IDが不正です", 400)
		return
	}
	switch r.Method {
	case http.MethodPut:
		var v struct {
			Name          string `json:"name"`
			Price         int    `json:"price"`
			Stock         int    `json:"stock"`
			ImageFilename string `json:"image_filename"`
			Description   string `json:"description"`
			Category      string `json:"category"`
			Image2        string `json:"image2"`
			Image3        string `json:"image3"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&v); err != nil {
			http.Error(w, "入力形式が不正です", 400)
			return
		}
		v.Name = strings.TrimSpace(v.Name)
		if !validProduct(v.Name, v.Price, v.Stock, v.ImageFilename) || !validProduct(v.Name, v.Price, v.Stock, v.Image2) || !validProduct(v.Name, v.Price, v.Stock, v.Image3) || len(v.Description) > 6000 || len(v.Category) > 200 {
			http.Error(w, "商品情報が不正です", 400)
			return
		}
		res, err := db.Exec("UPDATE products SET name=?,price=?,stock=?,image_filename=?,description=?,category=?,image2=?,image3=? WHERE id=? AND is_active=1", v.Name, v.Price, v.Stock, nullableFilename(v.ImageFilename), v.Description, strings.TrimSpace(v.Category), v.Image2, v.Image3, id)
		if err != nil {
			http.Error(w, "更新失敗", 500)
			return
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			http.Error(w, "商品がありません", 404)
			return
		}
		writeJSON(w, 200, map[string]string{"message": "更新しました"})
	case http.MethodDelete:
		res, err := db.Exec("UPDATE products SET is_active=0 WHERE id=? AND is_active=1", id)
		if err != nil {
			http.Error(w, "非表示処理失敗", 500)
			return
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			http.Error(w, "商品がありません", 404)
			return
		}
		writeJSON(w, 200, map[string]string{"message": "非表示にしました"})
	default:
		http.Error(w, "Method not allowed", 405)
	}
}
func adminUploadHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	const maxImage = 5 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxImage+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		http.Error(w, "ファイルが大きすぎるか形式が不正です", 400)
		return
	}
	f, header, err := r.FormFile("image")
	if err != nil {
		http.Error(w, "画像がありません", 400)
		return
	}
	defer f.Close()
	if header.Size <= 0 || header.Size > maxImage {
		http.Error(w, "画像は5MB以下にしてください", 400)
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, maxImage+1))
	if err != nil || len(data) > maxImage {
		http.Error(w, "画像が大きすぎます", 400)
		return
	}
	mime := http.DetectContentType(data)
	ext := ""
	switch mime {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	default:
		http.Error(w, "JPEG・PNG・WebPのみ使用できます", 400)
		return
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8000 || cfg.Height > 8000 {
		http.Error(w, "画像データが不正です", 400)
		return
	}
	if (mime == "image/jpeg" && format != "jpeg") || (mime == "image/png" && format != "png") || (mime == "image/webp" && format != "webp") {
		http.Error(w, "画像形式が一致しません", 400)
		return
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		http.Error(w, "保存失敗", 500)
		return
	}
	filename := hex.EncodeToString(b) + ext
	if err := os.MkdirAll("static/uploads", 0755); err != nil {
		http.Error(w, "保存失敗", 500)
		return
	}
	out, err := os.OpenFile(filepath.Join("static/uploads", filename), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		http.Error(w, "保存失敗", 500)
		return
	}
	_, err = out.Write(data)
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		os.Remove(filepath.Join("static/uploads", filename))
		http.Error(w, "保存失敗", 500)
		return
	}
	writeJSON(w, 201, map[string]string{"image_filename": filename, "image_url": productImageURL(filename)})
}
func setAdminCommand() {
	// 実行例: go run main.go --set-admin admin1
	if len(os.Args) != 3 {
		log.Fatal("使用方法: go run main.go --set-admin ユーザー名")
	}
	name := strings.TrimSpace(os.Args[2])
	if name == "" {
		log.Fatal("ユーザー名を指定してください")
	}
	var err error
	db, err = sql.Open("sqlite", "./ec.db")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	initDB()
	fmt.Print("管理者パスワード（画面には表示されません）: ")
	pass, err := term.ReadPassword(int(syscall.Stdin))
	fmt.Println()
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		for i := range pass {
			pass[i] = 0
		}
	}()
	if len(pass) < 12 || len(pass) > 72 {
		log.Fatal("管理者パスワードは12～72バイトにしてください")
	}
	hash, err := bcrypt.GenerateFromPassword(pass, bcrypt.DefaultCost)
	if err != nil {
		log.Fatal(err)
	}
	// 既存の一般顧客を昇格させず、管理者専用ユーザーを新規作成する。
	_, err = db.Exec("INSERT INTO users(username,password_hash,is_admin) VALUES(?,?,1)", name, string(hash))
	if err != nil {
		log.Fatal("管理者を作成できません。別のユーザー名を指定してください: ", err)
	}
	fmt.Println("管理者アカウントを作成しました。通常起動は go run main.go です")
}

// ===== 第23回 配送管理 =====
type ShipmentResponse struct {
	GroupID        int64  `json:"group_id"`
	Address        string `json:"address"`
	Carrier        string `json:"carrier"`
	Tracking       string `json:"tracking"`
	ExchangeTarget string `json:"exchange_target"`
	ID             int64  `json:"id"`
	ProductName    string `json:"product_name"`
	Quantity       int    `json:"quantity"`
	CreatedAt      string `json:"created_at"`
	ShippingStatus string `json:"shipping_status"`
	PaymentStatus  string `json:"payment_status"`
}

func adminShipmentsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", 405)
		return
	}
	rows, err := db.Query(`SELECT o.id,p.name,o.quantity,o.created_at,o.shipping_status,
 COALESCE((SELECT status FROM payments pay WHERE pay.order_id=o.id ORDER BY id DESC LIMIT 1), 'unpaid'),
 o.group_id,o.address_snapshot,o.carrier,o.tracking,
 COALESCE((SELECT p2.name FROM exchanges e JOIN products p2 ON p2.id=e.target_id WHERE e.order_id=o.id AND e.status='pending'),'')
 FROM orders o JOIN products p ON p.id=o.product_id ORDER BY o.id DESC`)
	if err != nil {
		http.Error(w, "配送一覧取得失敗", 500)
		return
	}
	defer rows.Close()
	items := []ShipmentResponse{}
	for rows.Next() {
		var item ShipmentResponse
		if err := rows.Scan(&item.ID, &item.ProductName, &item.Quantity, &item.CreatedAt, &item.ShippingStatus, &item.PaymentStatus, &item.GroupID, &item.Address, &item.Carrier, &item.Tracking, &item.ExchangeTarget); err != nil {
			http.Error(w, "配送一覧取得失敗", 500)
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "配送一覧取得失敗", 500)
		return
	}
	writeJSON(w, 200, items)
}
func adminDispatchHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var req struct {
		OrderID  int64  `json:"order_id"`
		Carrier  string `json:"carrier"`
		Tracking string `json:"tracking"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.OrderID <= 0 {
		http.Error(w, "有効なorder_idを指定してください", 400)
		return
	}
	if len(req.Carrier) > 200 || len(req.Tracking) > 200 || (strings.TrimSpace(req.Carrier) == "") != (strings.TrimSpace(req.Tracking) == "") {
		http.Error(w, "配送業者と追跡番号は両方入力してください", 400)
		return
	}
	// 単一UPDATEで決済済み・未発送・存在する注文だけを原子的に更新する。
	result, err := db.Exec(`UPDATE orders SET shipping_status='発送済み',carrier=?,tracking=?
 WHERE id=? AND shipping_status='受付'
 AND EXISTS(SELECT 1 FROM payments WHERE payments.order_id=orders.id AND payments.status='paid')`, strings.TrimSpace(req.Carrier), strings.TrimSpace(req.Tracking), req.OrderID)
	if err != nil {
		http.Error(w, "発送更新失敗", 500)
		return
	}
	n, err := result.RowsAffected()
	if err != nil {
		http.Error(w, "発送更新確認失敗", 500)
		return
	}
	if n != 1 {
		http.Error(w, "注文が存在しない、未決済、または発送済みです", 409)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"order_id": req.OrderID, "shipping_status": "発送済み"})
}

// ===== 第24回 キャンセル・返品・在庫戻し・模擬返金 =====
func cancelOrderHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !verifySameOrigin(w, r) {
		return
	}
	var req struct {
		OrderID int64 `json:"order_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.OrderID <= 0 {
		http.Error(w, "有効なorder_idを指定してください", http.StatusBadRequest)
		return
	}

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "トランザクション開始失敗", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	// 本人の未発送('受付')注文のみ原子的にキャンセル済みに更新する
	res, err := tx.Exec(`UPDATE orders SET shipping_status = 'キャンセル済み'
 WHERE id = ? AND user_id = ? AND shipping_status = '受付'`, req.OrderID, userID)
	if err != nil {
		http.Error(w, "キャンセル更新失敗", http.StatusInternalServerError)
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		http.Error(w, "キャンセル確認失敗", http.StatusInternalServerError)
		return
	}
	if n != 1 {
		http.Error(w, "発送済みのためキャンセルできないか、対象の注文がありません", http.StatusConflict)
		return
	}

	// 商品IDと注文数量を取得して在庫を戻す
	var productID, quantity int
	if err := tx.QueryRow("SELECT product_id, quantity FROM orders WHERE id = ?", req.OrderID).Scan(&productID, &quantity); err != nil {
		http.Error(w, "注文詳細取得失敗", http.StatusInternalServerError)
		return
	}
	if _, err := tx.Exec("UPDATE products SET stock = stock + ? WHERE id = ?", quantity, productID); err != nil {
		http.Error(w, "在庫戻し失敗", http.StatusInternalServerError)
		return
	}

	// 決済済み('paid')レコードがあれば模擬返金('refunded')へ更新する
	if _, err := tx.Exec("UPDATE payments SET status = 'refunded' WHERE order_id = ? AND status = 'paid'", req.OrderID); err != nil {
		http.Error(w, "返金処理失敗", http.StatusInternalServerError)
		return
	}

	if err := tx.Commit(); err != nil {
		http.Error(w, "キャンセル確定失敗", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"order_id": req.OrderID, "shipping_status": "キャンセル済み", "message": "注文をキャンセルし、在庫を戻しました"})
}

func returnOrderHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	userID, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", http.StatusUnauthorized)
		return
	}
	if !verifySameOrigin(w, r) {
		return
	}
	var req struct {
		OrderID int64 `json:"order_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.OrderID <= 0 {
		http.Error(w, "有効なorder_idを指定してください", http.StatusBadRequest)
		return
	}

	// 本人の'発送済み'かつ決済済み('paid')注文のみ'返品申請中'へ更新する
	res, err := db.Exec(`UPDATE orders SET shipping_status = '返品申請中'
 WHERE id = ? AND user_id = ? AND shipping_status IN ('発送済み','配達済み')
 AND EXISTS(SELECT 1 FROM payments WHERE payments.order_id = orders.id AND payments.status = 'paid')`, req.OrderID, userID)
	if err != nil {
		http.Error(w, "返品申請失敗", http.StatusInternalServerError)
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		http.Error(w, "返品申請確認失敗", http.StatusInternalServerError)
		return
	}
	if n != 1 {
		http.Error(w, "返品申請できる状態ではありません（発送済み・決済済みの注文のみ申請可能です）", http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"order_id": req.OrderID, "shipping_status": "返品申請中", "message": "返品申請を受け付けました"})
}

func adminApproveReturnHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		OrderID int64 `json:"order_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.OrderID <= 0 {
		http.Error(w, "有効なorder_idを指定してください", http.StatusBadRequest)
		return
	}

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "トランザクション開始失敗", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	// トランザクション内で注文状態と決済状態を厳密に再確認する
	var productID, quantity int
	var shippingStatus string
	err = tx.QueryRow("SELECT product_id, quantity, shipping_status FROM orders WHERE id = ?", req.OrderID).Scan(&productID, &quantity, &shippingStatus)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "対象の注文が存在しません", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "注文情報の取得に失敗しました", http.StatusInternalServerError)
		return
	}
	if shippingStatus != "返品申請中" {
		http.Error(w, "返品申請中の注文のみ承認できます", http.StatusConflict)
		return
	}

	var paymentID int64
	var paymentStatus string
	err = tx.QueryRow("SELECT id, status FROM payments WHERE order_id = ? ORDER BY id DESC LIMIT 1", req.OrderID).Scan(&paymentID, &paymentStatus)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "決済記録が存在しないため返品承認できません", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "決済状態の再確認に失敗しました", http.StatusInternalServerError)
		return
	}
	if paymentStatus != "paid" {
		http.Error(w, fmt.Sprintf("決済状態が不正なため返品承認できません（現在: %s）", paymentStatus), http.StatusConflict)
		return
	}

	// 配送状態を '返品済み' に更新
	res, err := tx.Exec("UPDATE orders SET shipping_status = '返品済み' WHERE id = ? AND shipping_status = '返品申請中'", req.OrderID)
	if err != nil {
		http.Error(w, "返品承認更新失敗", http.StatusInternalServerError)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "返品状態の競合が発生しました", http.StatusConflict)
		return
	}

	// 在庫を戻す
	if _, err := tx.Exec("UPDATE products SET stock = stock + ? WHERE id = ?", quantity, productID); err != nil {
		http.Error(w, "在庫戻し失敗", http.StatusInternalServerError)
		return
	}

	// 模擬返金（payments.status を 'refunded' に更新し、対象レコードが更新されたことを検証）
	payRes, err := tx.Exec("UPDATE payments SET status = 'refunded' WHERE id = ? AND status = 'paid'", paymentID)
	if err != nil {
		http.Error(w, "返金処理失敗", http.StatusInternalServerError)
		return
	}
	if payAffected, _ := payRes.RowsAffected(); payAffected != 1 {
		http.Error(w, "決済記録との不整合により返金処理に失敗しました", http.StatusConflict)
		return
	}

	if err := tx.Commit(); err != nil {
		http.Error(w, "返品承認確定失敗", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"order_id": req.OrderID, "shipping_status": "返品済み", "payment_status": "refunded", "message": "返品を承認し、在庫戻しと模擬返金を完了しました"})
}

func adminRejectReturnHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		OrderID int64 `json:"order_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.OrderID <= 0 {
		http.Error(w, "有効なorder_idを指定してください", http.StatusBadRequest)
		return
	}

	// '返品申請中'の注文のみ'返品却下'へ更新する。在庫・決済は変更しない
	res, err := db.Exec(`UPDATE orders SET shipping_status = '返品却下'
 WHERE id = ? AND shipping_status = '返品申請中'`, req.OrderID)
	if err != nil {
		http.Error(w, "返品却下更新失敗", http.StatusInternalServerError)
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		http.Error(w, "返品却下確認失敗", http.StatusInternalServerError)
		return
	}
	if n != 1 {
		http.Error(w, "返品申請中の注文が見つかりません", http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"order_id": req.OrderID, "shipping_status": "返品却下", "message": "返品申請を却下しました"})
}

// 模擬返金失敗を記録する管理者用API（決済不整合や返金エラーの表現・検証用）
func adminRefundFailHandler(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		OrderID int64 `json:"order_id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.OrderID <= 0 {
		http.Error(w, "有効なorder_idを指定してください", http.StatusBadRequest)
		return
	}

	tx, err := db.Begin()
	if err != nil {
		http.Error(w, "トランザクション開始失敗", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	var shippingStatus string
	if err := tx.QueryRow("SELECT shipping_status FROM orders WHERE id = ?", req.OrderID).Scan(&shippingStatus); err != nil {
		http.Error(w, "対象の注文が存在しません", http.StatusNotFound)
		return
	}
	if shippingStatus != "返品申請中" {
		http.Error(w, "返品申請中の注文のみ返金失敗を記録できます", http.StatusConflict)
		return
	}

	res, err := tx.Exec("UPDATE payments SET status = 'refund_failed' WHERE order_id = ? AND status = 'paid'", req.OrderID)
	if err != nil {
		http.Error(w, "返金失敗の記録に失敗しました", http.StatusInternalServerError)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "決済済みの記録が見つからないため更新できません", http.StatusConflict)
		return
	}

	if err := tx.Commit(); err != nil {
		http.Error(w, "更新確定失敗", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"order_id": req.OrderID, "payment_status": "refund_failed", "message": "返金失敗（refund_failed）を記録しました"})
}

// ===== 第26回 追加機能 =====
func initExtraDB() {
	tx, err := db.Begin()
	if err != nil {
		log.Fatal(err)
	}
	defer tx.Rollback()
	must := func(q string) {
		if _, e := tx.Exec(q); e != nil {
			log.Fatal("追加機能DB移行: ", e)
		}
	}
	for _, c := range []struct{ table, col, def string }{
		{"products", "description", "TEXT NOT NULL DEFAULT ''"}, {"products", "category", "TEXT NOT NULL DEFAULT ''"},
		{"products", "image2", "TEXT NOT NULL DEFAULT ''"}, {"products", "image3", "TEXT NOT NULL DEFAULT ''"},
		{"orders", "group_id", "INTEGER NOT NULL DEFAULT 0"}, {"orders", "unit_price", "INTEGER NOT NULL DEFAULT 0"},
		{"orders", "address_snapshot", "TEXT NOT NULL DEFAULT ''"}, {"orders", "carrier", "TEXT NOT NULL DEFAULT ''"}, {"orders", "tracking", "TEXT NOT NULL DEFAULT ''"},
		{"payments", "coupon", "TEXT NOT NULL DEFAULT ''"},
	} {
		var n int
		if e := tx.QueryRow("SELECT COUNT(*) FROM pragma_table_info('"+c.table+"') WHERE name=?", c.col).Scan(&n); e != nil {
			log.Fatal(e)
		}
		if n == 0 {
			must("ALTER TABLE " + c.table + " ADD COLUMN " + c.col + " " + c.def)
		}
	}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS order_groups(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER,created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`INSERT INTO order_groups(id,user_id,created_at) SELECT id,user_id,created_at FROM orders WHERE group_id=0`,
		`UPDATE orders SET group_id=id,unit_price=COALESCE((SELECT price FROM products WHERE id=orders.product_id),0) WHERE group_id=0`,
		`CREATE TABLE IF NOT EXISTS addresses(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER NOT NULL,label TEXT NOT NULL,address TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS wishlists(user_id INTEGER NOT NULL,product_id INTEGER NOT NULL,PRIMARY KEY(user_id,product_id))`,
		`CREATE TABLE IF NOT EXISTS carts(user_id INTEGER NOT NULL,product_id INTEGER NOT NULL,quantity INTEGER NOT NULL CHECK(quantity>0),PRIMARY KEY(user_id,product_id))`,
		`CREATE TABLE IF NOT EXISTS reviews(user_id INTEGER NOT NULL,product_id INTEGER NOT NULL,stars INTEGER NOT NULL CHECK(stars BETWEEN 1 AND 5),comment TEXT NOT NULL,PRIMARY KEY(user_id,product_id))`,
		`CREATE TABLE IF NOT EXISTS notices(id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER NOT NULL,message TEXT NOT NULL,created_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS coupons(code TEXT PRIMARY KEY,percent INTEGER NOT NULL CHECK(percent BETWEEN 1 AND 99),expires_at TEXT NOT NULL,active INTEGER NOT NULL DEFAULT 1)`,
		`INSERT OR IGNORE INTO coupons(code,percent,expires_at) VALUES('WELCOME10',10,datetime('now','+30 days'))`,
		`CREATE TABLE IF NOT EXISTS coupon_uses(user_id INTEGER NOT NULL,code TEXT NOT NULL,PRIMARY KEY(user_id,code))`,
		`CREATE TABLE IF NOT EXISTS exchanges(id INTEGER PRIMARY KEY AUTOINCREMENT,order_id INTEGER NOT NULL,target_id INTEGER NOT NULL,previous_status TEXT NOT NULL,status TEXT NOT NULL,replacement_id INTEGER)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS exchange_one_pending ON exchanges(order_id) WHERE status='pending'`,
		`CREATE TRIGGER IF NOT EXISTS notice_order AFTER INSERT ON orders WHEN NEW.user_id IS NOT NULL BEGIN INSERT INTO notices(user_id,message) VALUES(NEW.user_id,'注文登録：注文番号 '||NEW.group_id||' 明細 '||NEW.id); END`,
		`CREATE TRIGGER IF NOT EXISTS notice_shipping AFTER UPDATE OF shipping_status ON orders WHEN NEW.user_id IS NOT NULL AND OLD.shipping_status<>NEW.shipping_status BEGIN INSERT INTO notices(user_id,message) VALUES(NEW.user_id,'注文 '||NEW.group_id||' 明細 '||NEW.id||'：'||NEW.shipping_status); END`,
		`CREATE TRIGGER IF NOT EXISTS notice_paid AFTER INSERT ON payments WHEN NEW.status='paid' BEGIN INSERT INTO notices(user_id,message) SELECT user_id,'決済完了：注文 '||group_id||' 明細 '||id FROM orders WHERE id=NEW.order_id AND user_id IS NOT NULL; END`,
		`CREATE TRIGGER IF NOT EXISTS notice_refund AFTER UPDATE OF status ON payments WHEN OLD.status<>NEW.status AND NEW.status IN ('refunded','refund_failed') BEGIN INSERT INTO notices(user_id,message) SELECT user_id,'明細 '||id||CASE NEW.status WHEN 'refunded' THEN '：返金完了' ELSE '：返金失敗' END FROM orders WHERE id=NEW.order_id AND user_id IS NOT NULL; END`,
	} {
		must(q)
	}
	if err = tx.Commit(); err != nil {
		log.Fatal(err)
	}
}

func registerExtraRoutes() {
	routes := map[string]http.HandlerFunc{
		"/api/addresses": addressesHandler, "/api/wishlist": wishlistHandler, "/api/cart": cartHandler,
		"/api/cart/checkout": checkoutHandler, "/api/reviews": reviewsHandler, "/api/notices": noticesHandler,
		"/api/receipt": receiptHandler, "/api/payment-quote": func(w http.ResponseWriter, r *http.Request) { paymentExtra(w, r, true) },
		"/api/admin/shipments/delivered": deliveredHandler, "/api/orders/exchange": exchangeRequestHandler,
		"/api/admin/exchanges": exchangeAdminHandler,
	}
	for path, h := range routes {
		http.HandleFunc(path, h)
	}
}

func customer(w http.ResponseWriter, r *http.Request) (int64, bool) {
	uid, ok := currentUserID(r)
	if !ok {
		http.Error(w, "ログインが必要です", 401)
		return 0, false
	}
	if !verifySameOrigin(w, r) {
		return 0, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return uid, true
}
func decodeExtra(w http.ResponseWriter, r *http.Request, v interface{}) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil {
		http.Error(w, "入力形式が不正です", 400)
		return false
	}
	return true
}
func methodExtra(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		http.Error(w, "Method not allowed", 405)
		return false
	}
	return true
}
func extraError(w http.ResponseWriter, err error) {
	log.Println(err)
	http.Error(w, "処理に失敗しました", 500)
}
func extraOK(w http.ResponseWriter) {
	writeJSON(w, 200, map[string]string{"message": "保存しました"})
}

func addressesHandler(w http.ResponseWriter, r *http.Request) {
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case "GET":
		rows, e := db.Query("SELECT id,label,address FROM addresses WHERE user_id=? ORDER BY id", uid)
		if e != nil {
			extraError(w, e)
			return
		}
		defer rows.Close()
		items := []map[string]interface{}{}
		for rows.Next() {
			var id int64
			var label, address string
			if e = rows.Scan(&id, &label, &address); e != nil {
				extraError(w, e)
				return
			}
			items = append(items, map[string]interface{}{"id": id, "label": label, "address": address})
		}
		if e = rows.Err(); e != nil {
			extraError(w, e)
			return
		}
		writeJSON(w, 200, items)
	case "POST", "PUT", "DELETE":
		var v struct {
			ID      int64  `json:"id"`
			Label   string `json:"label"`
			Address string `json:"address"`
		}
		if !decodeExtra(w, r, &v) {
			return
		}
		v.Label = strings.TrimSpace(v.Label)
		v.Address = strings.TrimSpace(v.Address)
		var res sql.Result
		var e error
		if r.Method == "DELETE" {
			res, e = db.Exec("DELETE FROM addresses WHERE id=? AND user_id=?", v.ID, uid)
		} else if v.Label == "" || v.Address == "" || len(v.Label) > 200 || len(v.Address) > 1000 {
			http.Error(w, "架空の住所と名称を入力してください", 400)
			return
		} else if r.Method == "POST" {
			res, e = db.Exec("INSERT INTO addresses(user_id,label,address) VALUES(?,?,?)", uid, v.Label, v.Address)
		} else {
			res, e = db.Exec("UPDATE addresses SET label=?,address=? WHERE id=? AND user_id=?", v.Label, v.Address, v.ID, uid)
		}
		if e != nil {
			extraError(w, e)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			http.Error(w, "対象なし", 404)
			return
		}
		extraOK(w)
	default:
		http.Error(w, "Method not allowed", 405)
	}
}
func wishlistHandler(w http.ResponseWriter, r *http.Request) {
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	if r.Method == "GET" {
		rows, e := db.Query("SELECT p.id,p.name,p.price,p.is_active FROM wishlists w JOIN products p ON p.id=w.product_id WHERE w.user_id=? ORDER BY p.id", uid)
		if e != nil {
			extraError(w, e)
			return
		}
		defer rows.Close()
		list := []map[string]interface{}{}
		for rows.Next() {
			var id, price, active int
			var name string
			if e = rows.Scan(&id, &name, &price, &active); e != nil {
				extraError(w, e)
				return
			}
			list = append(list, map[string]interface{}{"id": id, "name": name, "price": price, "is_active": active})
		}
		if e = rows.Err(); e != nil {
			extraError(w, e)
			return
		}
		writeJSON(w, 200, list)
		return
	}
	if r.Method != "POST" && r.Method != "DELETE" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var v struct {
		ProductID int `json:"product_id"`
	}
	if !decodeExtra(w, r, &v) {
		return
	}
	var e error
	if r.Method == "POST" {
		_, e = db.Exec("INSERT OR IGNORE INTO wishlists(user_id,product_id) SELECT ?,id FROM products WHERE id=? AND is_active=1", uid, v.ProductID)
	} else {
		_, e = db.Exec("DELETE FROM wishlists WHERE user_id=? AND product_id=?", uid, v.ProductID)
	}
	if e != nil {
		extraError(w, e)
		return
	}
	extraOK(w)
}

type CartItem struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Price    int    `json:"price"`
	Quantity int    `json:"quantity"`
	Stock    int    `json:"stock"`
	Active   int    `json:"is_active"`
}

func cartHandler(w http.ResponseWriter, r *http.Request) {
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	if r.Method == "GET" {
		rows, e := db.Query("SELECT p.id,p.name,p.price,c.quantity,p.stock,p.is_active FROM carts c JOIN products p ON p.id=c.product_id WHERE c.user_id=? ORDER BY p.id", uid)
		if e != nil {
			extraError(w, e)
			return
		}
		defer rows.Close()
		list := []CartItem{}
		for rows.Next() {
			var v CartItem
			if e = rows.Scan(&v.ID, &v.Name, &v.Price, &v.Quantity, &v.Stock, &v.Active); e != nil {
				extraError(w, e)
				return
			}
			list = append(list, v)
		}
		if e = rows.Err(); e != nil {
			extraError(w, e)
			return
		}
		writeJSON(w, 200, list)
		return
	}
	if !methodExtra(w, r, "POST") {
		return
	}
	var v struct {
		Action string         `json:"action"`
		Items  []OrderRequest `json:"items"`
	}
	if !decodeExtra(w, r, &v) {
		return
	}
	if len(v.Items) == 0 || len(v.Items) > 100 || (v.Action != "set" && v.Action != "add" && v.Action != "merge") {
		http.Error(w, "カート指定が不正です", 400)
		return
	}
	tx, e := db.Begin()
	if e != nil {
		extraError(w, e)
		return
	}
	defer tx.Rollback()
	for _, it := range v.Items {
		if it.ProductID <= 0 || it.Quantity < 0 || it.Quantity > 1000000000 {
			http.Error(w, "数量が不正です", 400)
			return
		}
		if v.Action == "set" && it.Quantity == 0 {
			_, e = tx.Exec("DELETE FROM carts WHERE user_id=? AND product_id=?", uid, it.ProductID)
		} else {
			if it.Quantity == 0 {
				continue
			}
			var active int
			var stock int
			e = tx.QueryRow("SELECT is_active,stock FROM products WHERE id=?", it.ProductID).Scan(&active, &stock)
			if e != nil || active != 1 {
				if v.Action == "merge" {
					continue
				}
				http.Error(w, "公開商品ではありません", 409)
				return
			}
			quantity := it.Quantity
			var old int
			err := tx.QueryRow("SELECT quantity FROM carts WHERE user_id=? AND product_id=?", uid, it.ProductID).Scan(&old)
			if err != nil && err != sql.ErrNoRows {
				extraError(w, err)
				return
			}
			if v.Action == "add" {
				quantity += old
			}
			if v.Action == "merge" && old > quantity {
				quantity = old
			}
			if v.Action != "merge" && quantity > stock {
				http.Error(w, "在庫数を超えています", 409)
				return
			}
			if quantity > 1000000000 {
				http.Error(w, "数量が大きすぎます", 400)
				return
			}
			_, e = tx.Exec("INSERT INTO carts(user_id,product_id,quantity) VALUES(?,?,?) ON CONFLICT(user_id,product_id) DO UPDATE SET quantity=excluded.quantity", uid, it.ProductID, quantity)
		}
		if e != nil {
			extraError(w, e)
			return
		}
	}
	if e = tx.Commit(); e != nil {
		extraError(w, e)
		return
	}
	extraOK(w)
}

// 注文番号（親）と明細（従来のorders）を一括登録する。失敗時は全明細と在庫を取り消す。
func placeOrders(uid int64, items []OrderRequest, addressID int64, fromCart bool) (int64, []int64, error) {
	tx, e := db.Begin()
	if e != nil {
		return 0, nil, e
	}
	defer tx.Rollback()
	if fromCart {
		rows, e := tx.Query("SELECT product_id,quantity FROM carts WHERE user_id=? ORDER BY product_id", uid)
		if e != nil {
			return 0, nil, e
		}
		for rows.Next() {
			var it OrderRequest
			if e = rows.Scan(&it.ProductID, &it.Quantity); e != nil {
				rows.Close()
				return 0, nil, e
			}
			items = append(items, it)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return 0, nil, e
		}
	}
	if len(items) == 0 || len(items) > 100 {
		return 0, nil, errors.New("注文商品は1～100件にしてください")
	}
	address := ""
	if addressID != 0 {
		if e = tx.QueryRow("SELECT address FROM addresses WHERE id=? AND user_id=?", addressID, uid).Scan(&address); e != nil {
			return 0, nil, errors.New("本人の配送先を選択してください")
		}
	}
	groupRes, e := tx.Exec("INSERT INTO order_groups(user_id) VALUES(?)", uid)
	if e != nil {
		return 0, nil, e
	}
	group, e := groupRes.LastInsertId()
	if e != nil {
		return 0, nil, e
	}
	ids := []int64{}
	for _, it := range items {
		if it.ProductID <= 0 || it.Quantity <= 0 || it.Quantity > 1000000000 {
			return 0, nil, errors.New("商品・数量が不正です")
		}
		res, e := tx.Exec("UPDATE products SET stock=stock-? WHERE id=? AND is_active=1 AND stock>=?", it.Quantity, it.ProductID, it.Quantity)
		if e != nil {
			return 0, nil, e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return 0, nil, errors.New("在庫不足または非公開商品が含まれています")
		}
		res, e = tx.Exec("INSERT INTO orders(product_id,quantity,user_id,group_id,unit_price,address_snapshot) SELECT id,?,?,?,price,? FROM products WHERE id=?", it.Quantity, uid, group, address, it.ProductID)
		if e != nil {
			return 0, nil, e
		}
		id, e := res.LastInsertId()
		if e != nil {
			return 0, nil, e
		}
		ids = append(ids, id)
	}
	if fromCart {
		if _, e = tx.Exec("DELETE FROM carts WHERE user_id=?", uid); e != nil {
			return 0, nil, e
		}
	}
	if e = tx.Commit(); e != nil {
		return 0, nil, e
	}
	return group, ids, nil
}
func checkoutHandler(w http.ResponseWriter, r *http.Request) {
	if !methodExtra(w, r, "POST") {
		return
	}
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	var v struct {
		AddressID int64 `json:"address_id"`
	}
	if !decodeExtra(w, r, &v) {
		return
	}
	group, ids, e := placeOrders(uid, nil, v.AddressID, true)
	if e != nil {
		http.Error(w, e.Error(), 409)
		return
	}
	writeJSON(w, 201, map[string]interface{}{"group_id": group, "ids": ids})
}

// クーポンはアカウント単位で1回。明細別の割引額を決済記録に保存する。
func paymentExtra(w http.ResponseWriter, r *http.Request, quote bool) {
	if !methodExtra(w, r, "POST") {
		return
	}
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	var req PaymentRequest
	if !decodeExtra(w, r, &req) {
		return
	}
	if len(req.OrderIDs) == 0 || len(req.OrderIDs) > 100 || (!quote && req.Method != "credit" && req.Method != "bank" && req.Method != "cod") {
		http.Error(w, "決済指定が不正です", 400)
		return
	}
	tx, e := db.Begin()
	if e != nil {
		extraError(w, e)
		return
	}
	defer tx.Rollback()
	code := strings.ToUpper(strings.TrimSpace(req.Coupon))
	percent := int64(0)
	if code != "" {
		e = tx.QueryRow("SELECT percent FROM coupons WHERE code=? AND active=1 AND datetime(expires_at)>datetime('now') AND NOT EXISTS(SELECT 1 FROM coupon_uses WHERE user_id=? AND code=?)", code, uid, code).Scan(&percent)
		if e != nil {
			http.Error(w, "クーポンが無効・期限切れ・使用済みです", 409)
			return
		}
	}
	seen := map[int]bool{}
	total := int64(0)
	for _, id := range req.OrderIDs {
		if id <= 0 || seen[id] {
			http.Error(w, "注文IDが不正です", 400)
			return
		}
		seen[id] = true
		var amount int64
		e = tx.QueryRow("SELECT unit_price*quantity FROM orders WHERE id=? AND user_id=? AND shipping_status='受付' AND NOT EXISTS(SELECT 1 FROM payments WHERE order_id=orders.id)", id, uid).Scan(&amount)
		if e != nil || amount <= 0 || amount > 9007199254740991 {
			http.Error(w, "決済できない注文または金額です", 409)
			return
		}
		amount -= amount * percent / 100
		total += amount
		if total > 9007199254740991 {
			http.Error(w, "合計金額が大きすぎます", 400)
			return
		}
		if !quote {
			if _, e = tx.Exec("INSERT INTO payments(order_id,amount,method,status,coupon) VALUES(?,?,?,'paid',?)", id, amount, req.Method, code); e != nil {
				extraError(w, e)
				return
			}
		}
	}
	if total <= 0 {
		http.Error(w, "決済金額が不正です", 400)
		return
	}
	if quote {
		writeJSON(w, 200, map[string]interface{}{"amount": total, "percent": percent})
		return
	}
	if code != "" {
		if _, e = tx.Exec("INSERT INTO coupon_uses(user_id,code) VALUES(?,?)", uid, code); e != nil {
			extraError(w, e)
			return
		}
	}
	if e = tx.Commit(); e != nil {
		extraError(w, e)
		return
	}
	writeJSON(w, 201, map[string]interface{}{"message": "決済が完了しました", "status": "paid", "amount": total})
}

func reviewsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		id, e := strconv.Atoi(r.URL.Query().Get("id"))
		if e != nil || id < 1 {
			http.Error(w, "商品ID不正", 400)
			return
		}
		uid, _ := currentUserID(r)
		rows, e := db.Query("SELECT u.username,r.stars,r.comment,r.user_id FROM reviews r JOIN users u ON u.id=r.user_id JOIN products p ON p.id=r.product_id WHERE r.product_id=? AND p.is_active=1 ORDER BY r.user_id", id)
		if e != nil {
			extraError(w, e)
			return
		}
		items := []map[string]interface{}{}
		total := 0
		for rows.Next() {
			var name, comment string
			var stars int
			var owner int64
			if e = rows.Scan(&name, &stars, &comment, &owner); e != nil {
				rows.Close()
				extraError(w, e)
				return
			}
			total += stars
			items = append(items, map[string]interface{}{"username": name, "stars": stars, "comment": comment, "mine": uid != 0 && uid == owner})
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			extraError(w, e)
			return
		}
		var n int
		if e = db.QueryRow("SELECT COUNT(*) FROM orders o JOIN payments p ON p.order_id=o.id WHERE o.user_id=? AND o.product_id=? AND p.status='paid'", uid, id).Scan(&n); e != nil {
			extraError(w, e)
			return
		}
		avg := 0.0
		if len(items) > 0 {
			avg = float64(total) / float64(len(items))
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]interface{}{"items": items, "average": avg, "count": len(items), "can_review": n > 0})
		return
	}
	if !methodExtra(w, r, "POST") {
		return
	}
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	var v struct {
		ProductID int    `json:"product_id"`
		Stars     int    `json:"stars"`
		Comment   string `json:"comment"`
	}
	if !decodeExtra(w, r, &v) {
		return
	}
	if v.Stars < 1 || v.Stars > 5 || strings.TrimSpace(v.Comment) == "" || len(v.Comment) > 3000 {
		http.Error(w, "星評価またはコメントが不正です", 400)
		return
	}
	res, e := db.Exec(`INSERT INTO reviews(user_id,product_id,stars,comment) SELECT ?,?,?,? WHERE EXISTS(SELECT 1 FROM orders o JOIN payments p ON p.order_id=o.id JOIN products pr ON pr.id=o.product_id WHERE o.user_id=? AND o.product_id=? AND p.status='paid' AND pr.is_active=1) ON CONFLICT(user_id,product_id) DO UPDATE SET stars=excluded.stars,comment=excluded.comment`, uid, v.ProductID, v.Stars, v.Comment, uid, v.ProductID)
	if e != nil {
		extraError(w, e)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "決済済みの購入者のみ投稿できます", 403)
		return
	}
	extraOK(w)
}
func noticesHandler(w http.ResponseWriter, r *http.Request) {
	if !methodExtra(w, r, "GET") {
		return
	}
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	rows, e := db.Query("SELECT message,created_at FROM notices WHERE user_id=? ORDER BY id DESC", uid)
	if e != nil {
		extraError(w, e)
		return
	}
	defer rows.Close()
	items := []map[string]string{}
	for rows.Next() {
		var m, d string
		if e = rows.Scan(&m, &d); e != nil {
			extraError(w, e)
			return
		}
		items = append(items, map[string]string{"message": m, "created_at": d})
	}
	if e = rows.Err(); e != nil {
		extraError(w, e)
		return
	}
	writeJSON(w, 200, items)
}
func receiptHandler(w http.ResponseWriter, r *http.Request) {
	if !methodExtra(w, r, "GET") {
		return
	}
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	id, e := strconv.Atoi(r.URL.Query().Get("id"))
	if e != nil || id < 1 {
		http.Error(w, "明細ID不正", 400)
		return
	}
	var name, method, date, code string
	var amount, group int64
	e = db.QueryRow("SELECT pr.name,p.method,p.created_at,p.amount,o.group_id,p.coupon FROM orders o JOIN payments p ON p.order_id=o.id JOIN products pr ON pr.id=o.product_id WHERE o.id=? AND o.user_id=? AND p.status='paid' ORDER BY p.id DESC LIMIT 1", id, uid).Scan(&name, &method, &date, &amount, &group, &code)
	if e != nil {
		http.Error(w, "本人の決済済み明細がありません", 404)
		return
	}
	writeJSON(w, 200, map[string]interface{}{"id": id, "group_id": group, "name": name, "method": method, "created_at": date, "amount": amount, "coupon": code})
}
func deliveredHandler(w http.ResponseWriter, r *http.Request) {
	if !methodExtra(w, r, "POST") || !requireAdmin(w, r) {
		return
	}
	var v struct {
		OrderID  int64  `json:"order_id"`
		Carrier  string `json:"carrier"`
		Tracking string `json:"tracking"`
	}
	if !decodeExtra(w, r, &v) {
		return
	}
	v.Carrier = strings.TrimSpace(v.Carrier)
	v.Tracking = strings.TrimSpace(v.Tracking)
	if v.Carrier == "" || v.Tracking == "" || len(v.Carrier) > 200 || len(v.Tracking) > 200 {
		http.Error(w, "配送業者と追跡番号を入力してください", 400)
		return
	}
	res, e := db.Exec("UPDATE orders SET shipping_status='配達済み',carrier=?,tracking=? WHERE id=? AND shipping_status='発送済み' AND EXISTS(SELECT 1 FROM payments WHERE order_id=orders.id AND status='paid')", v.Carrier, v.Tracking, v.OrderID)
	if e != nil {
		extraError(w, e)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		http.Error(w, "発送済みの明細のみ配達済みにできます", 409)
		return
	}
	extraOK(w)
}

func exchangeRequestHandler(w http.ResponseWriter, r *http.Request) {
	if !methodExtra(w, r, "POST") {
		return
	}
	uid, ok := customer(w, r)
	if !ok {
		return
	}
	var v struct {
		OrderID   int64 `json:"order_id"`
		ProductID int   `json:"product_id"`
	}
	if !decodeExtra(w, r, &v) {
		return
	}
	tx, e := db.Begin()
	if e != nil {
		extraError(w, e)
		return
	}
	defer tx.Rollback()
	var status string
	var product, quantity int
	e = tx.QueryRow("SELECT shipping_status,product_id,quantity FROM orders WHERE id=? AND user_id=? AND shipping_status IN ('発送済み','配達済み') AND EXISTS(SELECT 1 FROM payments WHERE order_id=orders.id AND status='paid')", v.OrderID, uid).Scan(&status, &product, &quantity)
	if e != nil || v.ProductID == product {
		http.Error(w, "交換元または交換先が不正です", 409)
		return
	}
	var n int
	e = tx.QueryRow("SELECT COUNT(*) FROM products WHERE id=? AND is_active=1 AND stock>=?", v.ProductID, quantity).Scan(&n)
	if e != nil || n != 1 {
		http.Error(w, "交換先の在庫不足です", 409)
		return
	}
	if _, e = tx.Exec("INSERT INTO exchanges(order_id,target_id,previous_status,status) VALUES(?,?,?,'pending')", v.OrderID, v.ProductID, status); e != nil {
		extraError(w, e)
		return
	}
	if _, e = tx.Exec("UPDATE orders SET shipping_status='交換申請中' WHERE id=?", v.OrderID); e != nil {
		extraError(w, e)
		return
	}
	if e = tx.Commit(); e != nil {
		extraError(w, e)
		return
	}
	extraOK(w)
}
func exchangeAdminHandler(w http.ResponseWriter, r *http.Request) {
	if !methodExtra(w, r, "POST") || !requireAdmin(w, r) {
		return
	}
	var v struct {
		OrderID int64 `json:"order_id"`
		Approve bool  `json:"approve"`
	}
	if !decodeExtra(w, r, &v) {
		return
	}
	tx, e := db.Begin()
	if e != nil {
		extraError(w, e)
		return
	}
	defer tx.Rollback()
	var eid, uid, group, pid, amount int64
	var target, product, qty, price int
	var status, address, method, coupon string
	e = tx.QueryRow(`SELECT e.id,e.target_id,e.previous_status,o.user_id,o.group_id,o.product_id,o.quantity,o.unit_price,o.address_snapshot,p.id,p.amount,p.method,p.coupon FROM exchanges e JOIN orders o ON o.id=e.order_id JOIN payments p ON p.order_id=o.id WHERE e.order_id=? AND e.status='pending' AND o.shipping_status='交換申請中' AND p.status='paid'`, v.OrderID).Scan(&eid, &target, &status, &uid, &group, &product, &qty, &price, &address, &pid, &amount, &method, &coupon)
	if e != nil {
		http.Error(w, "交換申請中の明細がありません", 409)
		return
	}
	if !v.Approve {
		if _, e = tx.Exec("UPDATE exchanges SET status='rejected' WHERE id=?", eid); e != nil {
			extraError(w, e)
			return
		}
		if _, e = tx.Exec("UPDATE orders SET shipping_status=? WHERE id=?", status, v.OrderID); e != nil {
			extraError(w, e)
			return
		}
		if _, e = tx.Exec("INSERT INTO notices(user_id,message) VALUES(?,'交換申請を却下しました：明細 '||?)", uid, v.OrderID); e != nil {
			extraError(w, e)
			return
		}
	} else {
		res, e := tx.Exec("UPDATE products SET stock=stock-? WHERE id=? AND is_active=1 AND stock>=?", qty, target, qty)
		if e != nil {
			extraError(w, e)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			http.Error(w, "交換先の在庫不足。交換は未確定です", 409)
			return
		}
		if _, e = tx.Exec("UPDATE products SET stock=stock+? WHERE id=?", qty, product); e != nil {
			extraError(w, e)
			return
		}
		if _, e = tx.Exec("UPDATE orders SET shipping_status='交換済み' WHERE id=?", v.OrderID); e != nil {
			extraError(w, e)
			return
		}
		if _, e = tx.Exec("UPDATE payments SET status='exchanged' WHERE id=?", pid); e != nil {
			extraError(w, e)
			return
		}
		// 授業では交換時の追加請求・差額返金は行わず、決済記録金額を交換先明細へ引き継ぐ。
		res, e = tx.Exec("INSERT INTO orders(product_id,quantity,user_id,group_id,unit_price,address_snapshot) VALUES(?,?,?,?,?,?)", target, qty, uid, group, price, address)
		if e != nil {
			extraError(w, e)
			return
		}
		replacement, e := res.LastInsertId()
		if e != nil {
			extraError(w, e)
			return
		}
		if _, e = tx.Exec("INSERT INTO payments(order_id,amount,method,status,coupon) VALUES(?,?,?,'paid',?)", replacement, amount, method, coupon); e != nil {
			extraError(w, e)
			return
		}
		if _, e = tx.Exec("UPDATE exchanges SET status='approved',replacement_id=? WHERE id=?", replacement, eid); e != nil {
			extraError(w, e)
			return
		}
	}
	if e = tx.Commit(); e != nil {
		extraError(w, e)
		return
	}
	extraOK(w)
}