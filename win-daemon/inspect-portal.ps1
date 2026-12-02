param(
    [string]$PortalUrl = "http://172.16.8.22/",
    [string]$ProbeUrl = "http://connect.rom.miui.com/generate_204",
    [string]$OutFile = ""
)

$ErrorActionPreference = "Stop"

if ([string]::IsNullOrWhiteSpace($OutFile)) {
    $OutFile = Join-Path $PSScriptRoot "portal-inspect.txt"
}

function Invoke-DirectHttp {
    param(
        [string]$Url,
        [bool]$AllowRedirect = $true,
        [int]$TimeoutMs = 4000,
        [int]$MaxBytes = 262144
    )

    $result = [ordered]@{
        Url         = $Url
        FinalUrl    = $Url
        StatusCode  = 0
        ContentType = ""
        Location    = ""
        Text        = ""
        Error       = ""
    }

    try {
        [System.Net.HttpWebRequest]$req = [System.Net.WebRequest]::Create($Url)
        $req.Method = "GET"
        $req.Proxy = $null
        $req.AllowAutoRedirect = $AllowRedirect
        $req.Timeout = $TimeoutMs
        $req.ReadWriteTimeout = $TimeoutMs
        $req.UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) PortalInspector/1.0"
        $req.Headers.Add("Cache-Control", "no-cache")

        try {
            $resp = [System.Net.HttpWebResponse]$req.GetResponse()
        } catch [System.Net.WebException] {
            if ($_.Exception.Response -ne $null) {
                $resp = [System.Net.HttpWebResponse]$_.Exception.Response
            } else {
                throw
            }
        }

        try {
            $result.StatusCode = [int]$resp.StatusCode
            if ($resp.ResponseUri -ne $null) {
                $result.FinalUrl = $resp.ResponseUri.AbsoluteUri
            }
            $result.ContentType = [string]$resp.ContentType
            $loc = $resp.Headers["Location"]
            if ($loc -ne $null) {
                $result.Location = [string]$loc
            }

            $stream = $resp.GetResponseStream()
            if ($stream -ne $null) {
                $ms = New-Object System.IO.MemoryStream
                $buf = New-Object byte[] 8192
                $total = 0
                while ($total -lt $MaxBytes) {
                    $toRead = [Math]::Min($buf.Length, $MaxBytes - $total)
                    $read = $stream.Read($buf, 0, $toRead)
                    if ($read -le 0) { break }
                    $ms.Write($buf, 0, $read)
                    $total += $read
                }
                $bytes = $ms.ToArray()
                $ms.Dispose()
                $stream.Dispose()

                $result.Text = Decode-HtmlBytes -Bytes $bytes -ContentType $result.ContentType
            }
        } finally {
            $resp.Close()
        }
    } catch {
        $result.Error = $_.Exception.Message
    }

    return [PSCustomObject]$result
}

function Decode-HtmlBytes {
    param(
        [byte[]]$Bytes,
        [string]$ContentType
    )

    if ($null -eq $Bytes -or $Bytes.Length -eq 0) {
        return ""
    }

    $asciiHead = [System.Text.Encoding]::ASCII.GetString($Bytes, 0, [Math]::Min($Bytes.Length, 2048))
    $hint = ($ContentType + " " + $asciiHead).ToLowerInvariant()

    if ($hint -match "gb2312|gbk|gb18030") {
        try {
            $enc936 = [System.Text.Encoding]::GetEncoding(936)
            return $enc936.GetString($Bytes)
        } catch {
        }
    }

    return [System.Text.Encoding]::UTF8.GetString($Bytes)
}

function Resolve-ScriptUrls {
    param(
        [string]$BaseUrl,
        [string]$Html
    )

    $urls = New-Object System.Collections.Generic.List[string]
    if ([string]::IsNullOrWhiteSpace($Html)) {
        return $urls
    }

    try {
        $baseUri = New-Object System.Uri($BaseUrl)
    } catch {
        return $urls
    }

    $pattern = '(?is)<script\b[^>]*\bsrc\s*=\s*(?:"([^"]+)"|''([^'']+)''|([^\s>]+))'
    $scriptMatches = [regex]::Matches($Html, $pattern)
    foreach ($m in $scriptMatches) {
        $src = $m.Groups[1].Value
        if ([string]::IsNullOrEmpty($src)) { $src = $m.Groups[2].Value }
        if ([string]::IsNullOrEmpty($src)) { $src = $m.Groups[3].Value }
        if ([string]::IsNullOrWhiteSpace($src)) { continue }
        if ($src.StartsWith("data:", [System.StringComparison]::OrdinalIgnoreCase)) { continue }

        try {
            $resolved = New-Object System.Uri($baseUri, $src)
            $abs = $resolved.AbsoluteUri
            if (-not $urls.Contains($abs)) {
                $urls.Add($abs)
            }
        } catch {
        }
    }
    return $urls
}

$sb = New-Object System.Text.StringBuilder
$null = $sb.AppendLine("=== AutoLoginNetwork Portal Inspection ===")
$null = $sb.AppendLine("Timestamp: " + (Get-Date -Format "o"))
$null = $sb.AppendLine("PortalUrl: " + $PortalUrl)
$null = $sb.AppendLine("ProbeUrl : " + $ProbeUrl)
$null = $sb.AppendLine("")

# 1. Probe check (no redirect, no proxy)
$probeRes = Invoke-DirectHttp -Url $ProbeUrl -AllowRedirect $false -TimeoutMs 3000 -MaxBytes 16384
$null = $sb.AppendLine("---- [1] Probe Check ----")
$null = $sb.AppendLine("StatusCode: " + $probeRes.StatusCode)
$null = $sb.AppendLine("Location  : " + $probeRes.Location)
$null = $sb.AppendLine("Error     : " + $probeRes.Error)
if (-not [string]::IsNullOrWhiteSpace($probeRes.Text)) {
    $null = $sb.AppendLine("Body:")
    $null = $sb.AppendLine($probeRes.Text)
}
$null = $sb.AppendLine("")

# 2. Main portal + common Dr.COM static endpoints
$baseUri = New-Object System.Uri($PortalUrl)
$rootUrl = $baseUri.Scheme + "://" + $baseUri.Authority + "/"
$targets = New-Object System.Collections.Generic.List[string]
$targets.Add($PortalUrl)
foreach ($rel in @("0.htm", "a70.htm", "drcom/chkstatus?callback=dr1002")) {
    $u = $rootUrl + $rel
    if (-not $targets.Contains($u)) {
        $targets.Add($u)
    }
}

$discoveredScripts = New-Object System.Collections.Generic.List[string]

$idx = 2
foreach ($t in $targets) {
    $res = Invoke-DirectHttp -Url $t -AllowRedirect $true -TimeoutMs 4000 -MaxBytes 262144
    $null = $sb.AppendLine("---- [$idx] Endpoint: $t ----")
    $null = $sb.AppendLine("FinalUrl   : " + $res.FinalUrl)
    $null = $sb.AppendLine("StatusCode : " + $res.StatusCode)
    $null = $sb.AppendLine("ContentType: " + $res.ContentType)
    $null = $sb.AppendLine("Location   : " + $res.Location)
    $null = $sb.AppendLine("Error      : " + $res.Error)
    if (-not [string]::IsNullOrWhiteSpace($res.Text)) {
        $null = $sb.AppendLine("--- Body Start ---")
        $null = $sb.AppendLine($res.Text)
        $null = $sb.AppendLine("--- Body End ---")

        $found = Resolve-ScriptUrls -BaseUrl $res.FinalUrl -Html $res.Text
        foreach ($sUrl in $found) {
            if (-not $discoveredScripts.Contains($sUrl) -and $discoveredScripts.Count -lt 15) {
                $discoveredScripts.Add($sUrl)
            }
        }
    }
    $null = $sb.AppendLine("")
    $idx++
}

# 3. Referenced JS scripts
$null = $sb.AppendLine("---- [Scripts] Discovered (" + $discoveredScripts.Count + ") ----")
foreach ($sUrl in $discoveredScripts) {
    $sRes = Invoke-DirectHttp -Url $sUrl -AllowRedirect $true -TimeoutMs 4000 -MaxBytes 131072
    $null = $sb.AppendLine("=== Script: $sUrl ===")
    $null = $sb.AppendLine("StatusCode : " + $sRes.StatusCode)
    $null = $sb.AppendLine("ContentType: " + $sRes.ContentType)
    $null = $sb.AppendLine("Error      : " + $sRes.Error)
    if (-not [string]::IsNullOrWhiteSpace($sRes.Text)) {
        $null = $sb.AppendLine("--- JS Start (max 128KB) ---")
        $null = $sb.AppendLine($sRes.Text)
        $null = $sb.AppendLine("--- JS End ---")
    }
    $null = $sb.AppendLine("")
}

$utf8NoBom = New-Object System.Text.UTF8Encoding($false)
[System.IO.File]::WriteAllText($OutFile, $sb.ToString(), $utf8NoBom)

Write-Host "[OK] Portal inspection written to: $OutFile"
Write-Host "Discovered scripts: $($discoveredScripts.Count)"
