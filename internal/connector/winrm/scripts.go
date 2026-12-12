package winrm

// PowerShell scripts run on the host. They target Windows PowerShell 3.0+ (5.1 on every
// supported Windows Server). Parameters are prepended as `$Name='value'` assignments built
// with shellutil.PSQuote, never interpolated into the script text. winrmclient wraps every
// script with $ErrorActionPreference='Stop' and a try/catch that prints the error message to
// stderr and exits 1. Our own exit codes: 3 = not found, 4 = access denied.

// psCommon holds helpers shared by the file scripts.
const psCommon = `
function W($s) { [Console]::Out.WriteLine($s); [Console]::Out.Flush() }
function Open-Shared($p) { [IO.File]::Open($p, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]'ReadWrite, Delete') }
function Read-Full($s, $buf, [int]$n) { $r = 0; while ($r -lt $n) { $k = $s.Read($buf, $r, $n - $r); if ($k -le 0) { break }; $r += $k }; $r }
function Tail-Start($s, [int64]$len, [int]$n, [int64]$cap) {
  if ($n -le 0 -or $len -eq 0) { return $len }
  $end = $len
  $s.Position = $len - 1
  if ($s.ReadByte() -eq 10) { $end = $len - 1 }
  $pos = [int64]$end; $tb = New-Object byte[] 65536; $need = $n
  while ($pos -gt 0 -and ($len - $pos) -lt $cap) {
    $sz = [int][Math]::Min([int64]65536, $pos); $pos -= $sz
    $s.Position = $pos; $null = Read-Full $s $tb $sz
    $i = $sz - 1
    while ($i -ge 0) {
      $i = [Array]::LastIndexOf($tb, [byte]10, $i)
      if ($i -lt 0) { break }
      $need--
      if ($need -eq 0) { return $pos + $i + 1 }
      $i--
    }
  }
  [Math]::Max($pos, $len - $cap)
}
`

// listPS lists $P: "K d" + its entries for a directory, "K f" + the entries of its parent
// directory for a file. Entries are "t|size|mtime-unix|fullname".
const listPS = `
$i = Get-Item -LiteralPath $P -Force -ErrorAction SilentlyContinue
if (-not $i) { [Console]::Error.WriteLine('path does not exist: ' + $P); exit 3 }
if ($i.PSIsContainer) { $k = 'd'; $dir = $i.FullName } else { $k = 'f'; $dir = $i.DirectoryName }
[Console]::Out.WriteLine('K ' + $k)
$ep = New-Object DateTime(1970, 1, 1)
foreach ($x in @(Get-ChildItem -LiteralPath $dir -Force -ErrorAction SilentlyContinue | Select-Object -First 20000)) {
  if ($x.PSIsContainer) { $t = 'd'; $l = 0 } else { $t = 'f'; $l = $x.Length }
  [Console]::Out.WriteLine(('{0}|{1}|{2}|{3}' -f $t, $l, [int64][Math]::Floor(($x.LastWriteTimeUtc - $ep).TotalSeconds), $x.FullName))
}
`

// probePS prints d, f or n for $P.
const probePS = `
if (Test-Path -LiteralPath $P -PathType Container) { 'd' } elseif (Test-Path -LiteralPath $P -PathType Leaf) { 'f' } else { 'n' }
`

// checkFilesPS summarizes $P (file, or directory filtered by $F).
const checkFilesPS = `
$i = Get-Item -LiteralPath $P -Force -ErrorAction SilentlyContinue
if (-not $i) { [Console]::Error.WriteLine('path does not exist (yet): ' + $P); exit 3 }
if (-not $i.PSIsContainer) {
  $fh = [IO.File]::Open($i.FullName, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]'ReadWrite, Delete'); $fh.Dispose()
  [Console]::Out.WriteLine(('file is readable ({0} bytes, written {1:u})' -f $i.Length, $i.LastWriteTimeUtc)); exit 0
}
$files = @(Get-ChildItem -LiteralPath $i.FullName -File -Force | Where-Object { $F -eq '' -or $_.Name -like $F })
if ($files.Count -eq 0) { [Console]::Out.WriteLine('empty'); exit 0 }
$n = $files | Sort-Object LastWriteTimeUtc -Descending | Select-Object -First 1
[Console]::Out.WriteLine(('{0} files, newest {1} (written {2:u})' -f $files.Count, $n.Name, $n.LastWriteTimeUtc))
`

// readPagePS reads a page of $P: offset $O (negative: the last $N lines), at most $N lines
// and $Cap bytes. .gz files are decompressed in memory (up to $GzCap bytes). Output:
// "size|start|end|gz" and a base64 line with bytes [start, end).
const readPagePS = psCommon + `
$i = Get-Item -LiteralPath $P -Force -ErrorAction SilentlyContinue
if (-not $i -or $i.PSIsContainer) { [Console]::Error.WriteLine('file does not exist: ' + $P); exit 3 }
$fs = Open-Shared $i.FullName
try {
  $gz = 0; $s = $fs
  if ($i.Name -like '*.gz') {
    $gz = 1
    $z = New-Object IO.Compression.GZipStream($fs, [IO.Compression.CompressionMode]::Decompress)
    $s = New-Object IO.MemoryStream
    $b = New-Object byte[] 65536
    while ($true) {
      $k = $z.Read($b, 0, 65536); if ($k -le 0) { break }
      $s.Write($b, 0, $k)
      if ($s.Length -gt $GzCap) { [Console]::Error.WriteLine('the decompressed file is too large to page through here; download it instead'); exit 5 }
    }
  }
  $len = [int64]$s.Length
  if ($O -lt 0) { $start = [int64](Tail-Start $s $len $N $Cap) } else { $start = [Math]::Min([int64]$O, $len) }
  $avail = [int][Math]::Min([int64]$Cap, $len - $start)
  $buf = New-Object byte[] $avail
  $s.Position = $start
  $r = [int](Read-Full $s $buf $avail)
  $end = $r
  if ($O -ge 0) {
    $cnt = 0; $at = 0
    while ($cnt -lt $N -and $at -lt $r) {
      $j = [Array]::IndexOf($buf, [byte]10, $at, $r - $at)
      if ($j -lt 0) { break }
      $cnt++; $at = $j + 1
    }
    if ($cnt -ge $N) { $end = $at } elseif (($start + $r) -lt $len -and $at -gt 0) { $end = $at }
  }
  [Console]::Out.WriteLine(('{0}|{1}|{2}|{3}' -f $len, $start, ($start + $end), $gz))
  [Console]::Out.WriteLine([Convert]::ToBase64String($buf, 0, $end))
} finally { $fs.Dispose() }
`

// openPS streams $P as "S <size>" followed by base64 lines.
const openPS = psCommon + `
$i = Get-Item -LiteralPath $P -Force -ErrorAction SilentlyContinue
if (-not $i -or $i.PSIsContainer) { [Console]::Error.WriteLine('file does not exist: ' + $P); exit 3 }
$fs = Open-Shared $i.FullName
try {
  $total = [int64]$fs.Length
  W ('S ' + $total)
  $b = New-Object byte[] 196608
  $done = [int64]0
  while ($done -lt $total) {
    $k = [int](Read-Full $fs $b ([int][Math]::Min([int64]196608, $total - $done)))
    if ($k -le 0) { break }
    [Console]::Out.WriteLine([Convert]::ToBase64String($b, 0, $k))
    $done += $k
  }
  [Console]::Out.Flush()
} finally { $fs.Dispose() }
`

// searchPS greps $Files for $Pat (regex unless $Simple), case-insensitively, printing
// "path|line|text" for at most $Max hits.
const searchPS = `
$o = @{ LiteralPath = $Files; Pattern = $Pat; ErrorAction = 'SilentlyContinue' }
if ($Simple) { $o.SimpleMatch = $true }
Select-String @o | Select-Object -First $Max | ForEach-Object {
  $t = $_.Line
  if ($t.Length -gt 4096) { $t = $t.Substring(0, 4096) }
  [Console]::Out.WriteLine(('{0}|{1}|{2}' -f $_.Path, $_.LineNumber, $t))
}
[Console]::Out.Flush()
`

// tailFilePS follows a file. $Mode: file ($P is a file), dir (newest file in $P matching
// $F), auto (either). It polls every 2 seconds and prints:
//
//	S <pos> <path>  now following path from byte pos
//	D <base64>      data
//	R               file truncated or replaced, reading from the start
//	H               initial history sent
//	W               no file yet
//	E <message>     transient error
const tailFilePS = psCommon + `
$cur = $null; $pos = [int64]0; $ctime = $null; $hdone = $false; $wait = $false; $lastErr = ''
$chunk = 262144; $buf = New-Object byte[] $chunk
function Pick() {
  $x = Get-Item -LiteralPath $P -Force -ErrorAction SilentlyContinue
  if (-not $x) { return $null }
  if (-not $x.PSIsContainer) { if ($Mode -eq 'dir') { return $null }; return $x }
  if ($Mode -eq 'file') { return $null }
  Get-ChildItem -LiteralPath $x.FullName -File -Force -ErrorAction SilentlyContinue |
    Where-Object { ($F -eq '' -or $_.Name -like $F) -and $_.Name -notmatch '\.(gz|zip|7z|bz2|xz|zst)$' } |
    Sort-Object LastWriteTimeUtc -Descending | Select-Object -First 1
}
function Drain($path, [int64]$from, [int64]$limit) {
  $fs = Open-Shared $path
  try {
    $len = [int64]$fs.Length
    if ($from -ge $len) { return $from }
    $fs.Position = $from; $to = [Math]::Min($len, $from + $limit); $at = $from
    while ($at -lt $to) {
      $k = $fs.Read($buf, 0, [int][Math]::Min([int64]$chunk, $to - $at))
      if ($k -le 0) { break }
      W ('D ' + [Convert]::ToBase64String($buf, 0, $k))
      $at += $k
    }
    $at
  } finally { $fs.Dispose() }
}
while ($true) {
  try {
    $fi = Pick
    if (-not $fi) {
      if (-not $hdone) { W 'H'; $hdone = $true }
      if (-not $wait) { W 'W'; $wait = $true }
      Start-Sleep -Seconds 2
      continue
    }
    $wait = $false
    if ($cur -ne $fi.FullName) {
      if ($cur) {
        try { $null = Drain $cur $pos 8388608 } catch {}
        $pos = [int64]0
      } elseif ($RPath -ne '' -and $RPath -eq $fi.FullName -and $RPos -ge 0 -and $RPos -le $fi.Length) {
        $pos = [Math]::Max([int64]$RPos, [int64]$fi.Length - 8388608)
      } elseif ($Hist -eq 1) {
        $fs = Open-Shared $fi.FullName
        try { $pos = [int64](Tail-Start $fs ([int64]$fs.Length) $N 8388608) } finally { $fs.Dispose() }
      } else {
        $pos = [int64]$fi.Length
      }
      $cur = $fi.FullName; $ctime = $fi.CreationTimeUtc
      W ('S ' + $pos + ' ' + $cur)
    } elseif ($fi.Length -lt $pos -or $fi.CreationTimeUtc -ne $ctime) {
      $pos = [int64]0; $ctime = $fi.CreationTimeUtc
      W 'R'
    }
    $more = $false
    if ($fi.Length -gt $pos) {
      $pos = [int64](Drain $cur $pos 4194304)
      $more = ($fi.Length -gt $pos)
    }
    if (-not $hdone -and -not $more) { W 'H'; $hdone = $true }
    $lastErr = ''
    if (-not $more) { Start-Sleep -Seconds 2 }
  } catch {
    $m = $_.Exception.Message
    if ($m -ne $lastErr) { W ('E ' + $m); $lastErr = $m }
    if (-not $hdone) { W 'H'; $hdone = $true }
    Start-Sleep -Seconds 5
  }
}
`

// tailEventsPS follows channel $C. $Cond is an XPath condition list for System (may be
// empty). $After resumes after a record ID (-1: start now, with $N history lines when
// $Hist is 1). Output: "V <recordId> <unixMillis> <level> <eventId> <b64 provider>
// <b64 message>", "H" after history, "E <message>" for transient errors.
const tailEventsPS = `
function W($s) { [Console]::Out.WriteLine($s); [Console]::Out.Flush() }
function B($s) { if ($null -eq $s) { return '' }; [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes([string]$s)) }
$ep = New-Object DateTime(1970, 1, 1, 0, 0, 0, [DateTimeKind]::Utc)
function Q([int64]$after) {
  $cl = @()
  if ($Cond -ne '') { $cl += $Cond }
  if ($after -ge 0) { $cl += ('EventRecordID>' + $after) }
  if ($cl.Count -eq 0) { return '*' }
  '*[System[' + ($cl -join ' and ') + ']]'
}
function Reader($q, $reverse, $bm) {
  $eq = New-Object Diagnostics.Eventing.Reader.EventLogQuery($C, [Diagnostics.Eventing.Reader.PathType]::LogName, $q)
  $eq.ReverseDirection = $reverse
  if ($bm) { New-Object Diagnostics.Eventing.Reader.EventLogReader($eq, $bm) } else { New-Object Diagnostics.Eventing.Reader.EventLogReader($eq) }
}
function Emit($e) {
  $msg = $null
  try { $msg = $e.FormatDescription() } catch {}
  $t = 0
  if ($e.TimeCreated) { $t = [int64][Math]::Floor(($e.TimeCreated.ToUniversalTime() - $ep).TotalMilliseconds) }
  $lv = 0
  if ($e.Level) { $lv = [int]$e.Level }
  W ('V {0} {1} {2} {3} {4} {5}' -f $e.RecordId, $t, $lv, $e.Id, (B $e.ProviderName), (B $msg))
}
$last = [int64]-1; $bm = $null
if ($After -ge 0) {
  $last = [int64]$After
} elseif ($Hist -eq 1 -and $N -gt 0) {
  $r = Reader (Q -1) $true $null
  $evs = New-Object Collections.ArrayList
  try {
    while ($evs.Count -lt $N) { $e = $r.ReadEvent(); if ($null -eq $e) { break }; [void]$evs.Add($e) }
  } finally { $r.Dispose() }
  for ($i = $evs.Count - 1; $i -ge 0; $i--) {
    Emit $evs[$i]
    if ($evs[$i].RecordId -gt $last) { $last = [int64]$evs[$i].RecordId; $bm = $evs[$i].Bookmark }
  }
} else {
  $r = Reader '*' $true $null
  try { $e = $r.ReadEvent(); if ($e) { $last = [int64]$e.RecordId; $bm = $e.Bookmark } } finally { $r.Dispose() }
}
W 'H'
$lastErr = ''
while ($true) {
  try {
    if ($bm) { $r = Reader (Q -1) $false $bm } else { $r = Reader (Q $last) $false $null }
    $cnt = 0
    try {
      while ($cnt -lt 500) {
        $e = $r.ReadEvent()
        if ($null -eq $e) { break }
        $cnt++
        if ($e.RecordId -le $last) { continue }
        Emit $e
        $last = [int64]$e.RecordId; $bm = $e.Bookmark
      }
    } finally { $r.Dispose() }
    $lastErr = ''
    if ($cnt -lt 500) { Start-Sleep -Seconds 2 }
  } catch {
    $m = $_.Exception.Message
    if ($m -ne $lastErr) { W ('E ' + $m); $lastErr = $m }
    $bm = $null
    Start-Sleep -Seconds 5
  }
}
`

// checkChannelPS summarizes channel $C and verifies it is readable.
const checkChannelPS = `
$l = Get-WinEvent -ListLog $C
if (-not $l.IsEnabled) { [Console]::Out.WriteLine('disabled'); exit 0 }
try { $null = Get-WinEvent -LogName $C -MaxEvents 1 -ErrorAction Stop } catch { if ($_.FullyQualifiedErrorId -notlike 'NoMatchingEventsFound*') { throw } }
[Console]::Out.WriteLine(('{0} records, last written {1:u}' -f $l.RecordCount, $l.LastWriteTime))
`

// iisSitesPS lists IIS sites as "S|id|state|name|logdir" (state empty when read from
// applicationHost.config). With $Site set, only that site (by name or ID).
const iisSitesPS = `
$found = $false
try {
  Import-Module WebAdministration -ErrorAction Stop
  foreach ($s in @(Get-ChildItem IIS:\Sites -ErrorAction Stop)) {
    if ($Site -ne '' -and $s.Name -ne $Site -and [string]$s.Id -ne $Site) { continue }
    $d = $s.logFile.directory
    if (-not $d) { $d = '%SystemDrive%\inetpub\logs\LogFiles' }
    [Console]::Out.WriteLine(('S|{0}|{1}|{2}|{3}' -f $s.Id, $s.State, $s.Name, [Environment]::ExpandEnvironmentVariables($d)))
    $found = $true
  }
  [Console]::Out.WriteLine('M module')
} catch {
  try {
    $cfg = Join-Path $env:windir 'System32\inetsrv\config\applicationHost.config'
    if (Test-Path -LiteralPath $cfg) {
      [xml]$x = Get-Content -LiteralPath $cfg -Raw
      $sites = $x.configuration.'system.applicationHost'.sites
      $def = $null
      if ($sites.siteDefaults -and $sites.siteDefaults.logFile) { $def = $sites.siteDefaults.logFile.directory }
      foreach ($s in @($sites.site)) {
        if ($Site -ne '' -and $s.name -ne $Site -and [string]$s.id -ne $Site) { continue }
        $d = $null
        if ($s.logFile -and $s.logFile.directory) { $d = $s.logFile.directory } elseif ($def) { $d = $def } else { $d = '%SystemDrive%\inetpub\logs\LogFiles' }
        [Console]::Out.WriteLine(('S|{0}||{1}|{2}' -f $s.id, $s.name, [Environment]::ExpandEnvironmentVariables($d)))
        $found = $true
      }
      [Console]::Out.WriteLine('M config')
    } else { [Console]::Out.WriteLine('M none') }
  } catch { [Console]::Out.WriteLine('M denied ' + $_.Exception.Message) }
}
[Console]::Out.WriteLine('D ' + [Environment]::ExpandEnvironmentVariables('%SystemDrive%\inetpub\logs\LogFiles'))
`

// testPS reports facts for the connection test.
const testPS = `
[Console]::Out.WriteLine('ps ' + $PSVersionTable.PSVersion.ToString())
[Console]::Out.WriteLine('host ' + [Environment]::MachineName)
[Console]::Out.WriteLine('user ' + [Security.Principal.WindowsIdentity]::GetCurrent().Name)
$admin = (New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
[Console]::Out.WriteLine('admin ' + [int]$admin)
$iis = [int][bool](Get-Service -Name W3SVC -ErrorAction SilentlyContinue)
[Console]::Out.WriteLine('iis ' + $iis)
[Console]::Out.WriteLine('webadmin ' + [int][bool](Get-Module -ListAvailable -Name WebAdministration))
foreach ($c in 'Application', 'Security') {
  try { $null = Get-WinEvent -LogName $c -MaxEvents 1 -ErrorAction Stop; [Console]::Out.WriteLine('log ' + $c + ' ok') }
  catch { if ($_.FullyQualifiedErrorId -like 'NoMatchingEventsFound*') { [Console]::Out.WriteLine('log ' + $c + ' ok') } else { [Console]::Out.WriteLine('log ' + $c + ' denied ' + $_.Exception.Message) } }
}
`

// exploreRootPS lists event log channels with records ("L|count|lastwrite|name").
const exploreLogsPS = `
$pri = @('Application', 'System', 'Security', 'Setup')
Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | Where-Object { $_.RecordCount -gt 0 } |
  Sort-Object @{ Expression = { if ($pri -contains $_.LogName) { $pri.IndexOf($_.LogName) } else { 99 } } }, LogName |
  Select-Object -First 300 |
  ForEach-Object { [Console]::Out.WriteLine(('L|{0}|{1:u}|{2}' -f $_.RecordCount, $_.LastWriteTime, $_.LogName)) }
`
