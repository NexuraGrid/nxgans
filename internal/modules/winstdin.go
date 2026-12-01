package modules

// psReadStdin reads all of stdin into the MemoryStream $ms.
//
// Windows PowerShell 5.1 started by Win32-OpenSSH hangs forever when a script
// drains more than about 4 KiB of stdin in a tight loop ([Stream]::CopyTo
// included): seen on Windows 11 with the built-in OpenSSH server, where 4000
// bytes arrive and 8000 never do. Reading in chunks with a short pause between
// them gets every byte (19 MB in about 7 s), so every script that takes
// content over stdin reads it with this.
const psReadStdin = `$in = [Console]::OpenStandardInput(); $ms = New-Object IO.MemoryStream; $buf = New-Object byte[] 65536
while (($n = $in.Read($buf, 0, $buf.Length)) -gt 0) { $ms.Write($buf, 0, $n); Start-Sleep -Milliseconds 1 }`
