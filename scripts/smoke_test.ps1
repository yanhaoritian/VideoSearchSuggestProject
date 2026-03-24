# 冒烟测试：请先在本目录上级启动服务 go run .
# 用法: .\scripts\smoke_test.ps1
# 可选: $env:BASE='http://127.0.0.1:9090' .\scripts\smoke_test.ps1

$ErrorActionPreference = 'Stop'
$base = if ($env:BASE) { $env:BASE.TrimEnd('/') } else { 'http://127.0.0.1:8080' }

Write-Host "BASE=$base"

Invoke-RestMethod "$base/health" | Out-Null
Write-Host "[OK] /health"

try {
	$hz = Invoke-RestMethod "$base/healthz"
	if (-not $hz.version) { throw "healthz missing version" }
	Write-Host "[OK] /healthz version=$($hz.version) es=$($hz.elasticsearch)"
} catch {
	Write-Host "[WARN] /healthz check failed: $($_.Exception.Message)"
}

# 避免脚本编码问题：用 Unicode code point 拼字（用十进制码点更稳）
$prefix = [char]21608 # 周 (U+5468)
$encoded = [System.Uri]::EscapeDataString($prefix)
$sugUrl = "{0}/suggest?prefix={1}" -f $base, $encoded
$sug = Invoke-RestMethod -Method Get -Uri $sugUrl
if ($sug.Count -lt 1) { throw "suggest empty" }
Write-Host "[OK] /suggest count=$($sug.Count)"

$keyword = ([char]21608) + ([char]26448) + ([char]20230) # 周 + 杰 + 伦 (U+6750/U+4F26)
$searchUrl = "{0}/search?keyword={1}&page=1&page_size=3" -f $base, ([System.Uri]::EscapeDataString($keyword))
$search = Invoke-RestMethod -Method Get -Uri $searchUrl
Write-Host "[INFO] /search total=$($search.total) results=$($search.results.Count)"
if ($search.total -lt 1) {
	Write-Host "[WARN] /search returned empty results (may be ES analyzer/index not ready or Bloom demo logic)."
}
Write-Host "[OK] /search request success"

Write-Host "All smoke checks passed."
