# Run in PowerShell 7 on Windows with Go 1.27.5. No Steam service access.
[CmdletBinding()]
param([switch]$Fetch)
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot
$local = Join-Path $PSScriptRoot '.tools'
$deps = Join-Path $local 'deps'
if(Test-Path "$local/go/bin/go.exe"){
    $env:PATH = "$local\go\bin;$env:PATH"
}
$env:GOENV='off'
$env:GOTOOLCHAIN='local'
$env:GOFLAGS=''
$env:GOOS='windows'
$env:GOARCH='amd64'
$env:CGO_ENABLED='0'
$env:GOPATH=Join-Path $local 'gopath'
$env:GOCACHE=Join-Path $local 'cache'
$env:GOWORK='off'
$env:GOPROXY= if($Fetch){'https://proxy.golang.org'}else{'off'}
function Invoke-CheckedGo {
    & go @args
    if ($LASTEXITCODE -ne 0) {throw "Go task failed: $args"}
}
function Confirm-FileDigest($path,$expected){
    if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ne $expected){throw "Integrity check failed for $path"}
}
if((go version) -notmatch 'go1\.27\.5 '){throw 'Use pinned Go 1.27.5'}
$null=[IO.Directory]::CreateDirectory($deps)
$video='libopenh264-2.7.0-linux-arm64.8.so'
$opus='libopus0_1.3.1-3_arm64.deb'
if($Fetch){
    Invoke-CheckedGo mod download
    Invoke-WebRequest -Uri "https://ciscobinary.openh264.org/$video.bz2" -OutFile "$deps/$video.bz2"
    Invoke-WebRequest -Uri 'https://www.openh264.org/BINARY_LICENSE.txt' -OutFile "$deps/BINARY_LICENSE.txt"
    Invoke-WebRequest -Uri "https://deb.debian.org/debian/pool/main/o/opus/$opus" -OutFile "$deps/$opus"
}
Confirm-FileDigest 'roots.pem' 'e356a5219f234da64b8589947e3a6f1ed9fc0906358c8d354d804bf3c0ff2f12'
Confirm-FileDigest "$deps/BINARY_LICENSE.txt" 'bd9f363c5ea11ef723d0304cddacb5273c43c0e1194097c7a045d05273635418'
Confirm-FileDigest "$deps/$video.bz2" '74c7a1d02003d80daf2b4bc7bbb02f73e5548debd4c158b495e1f83d80ebd136'
Confirm-FileDigest "$deps/$opus" 'a7efb06da15cc7f1ffff62bfdd77ba43f2a2065b8b59185ad1d14031c5a9e354'
tar.exe -xf "$deps/$opus" -C "$deps" data.tar.xz
if ($LASTEXITCODE) {throw 'Opus extraction failed'}
tar.exe -xf "$deps/data.tar.xz" -C "$deps" './usr/lib/aarch64-linux-gnu/libopus.so.0.8.0' './usr/share/doc/libopus0/copyright'
if ($LASTEXITCODE) {throw 'Opus content missing'}
$audio="$deps/usr/lib/aarch64-linux-gnu/libopus.so.0.8.0"
Confirm-FileDigest $audio '70eda5b43974a0adfc9eea77f2a1c3dc0a49f68dd181b8cb1816e73bb2d38ccb'
Invoke-CheckedGo mod verify
Invoke-CheckedGo run ./internal/inspect "$deps/$video.bz2" $audio
Confirm-FileDigest "$deps/$video" '9ac664b0154fd0868491c2a904397b8a05779874c0603b8b1f16ad15de1ffd82'
Invoke-CheckedGo test -count=1 -v ./...
Invoke-CheckedGo vet ./...
Invoke-CheckedGo run .
$env:GOOS='linux'
$env:GOARCH='arm64'
$env:GOARM64='v8.0'
$dest=Join-Path $PSScriptRoot 'dist/Apps/RemotePlay'
foreach ($folder in 'lib','licenses','bin'){$null=[IO.Directory]::CreateDirectory("$dest/$folder")}
Invoke-CheckedGo vet ./...
Invoke-CheckedGo test -c -o "$local/arm.test" .
Invoke-CheckedGo build -trimpath -buildvcs=false -o "$PSScriptRoot/dist/remoteplay.debug" .
Invoke-CheckedGo build -trimpath -buildvcs=false -ldflags '-s -w' -o "$dest/bin/remoteplay" .
Copy-Item -LiteralPath "$deps/$video" -Destination "$dest/lib/libopenh264.so" -Force
Copy-Item -LiteralPath $audio -Destination "$dest/lib/libopus.so" -Force
Copy-Item -LiteralPath 'stock/config.json','icon.png' -Destination $dest -Force
$scriptText=[IO.File]::ReadAllText("$PSScriptRoot/stock/launch.sh").Replace("`r",'')
[IO.File]::WriteAllText("$dest/launch.sh",$scriptText)
$mod=Join-Path $env:GOPATH 'pkg/mod'
$licenseFiles=@{
    'Go'="$(go env GOROOT)/LICENSE"
    'GoFonts'="$mod/golang.org/x/image@v0.49.0/font/gofont/ttfs/README"
    'Image'="$mod/golang.org/x/image@v0.49.0/LICENSE"
    'Text'="$mod/golang.org/x/text@v0.45.0/LICENSE"
    'Protobuf'="$mod/google.golang.org/protobuf@v1.36.12/LICENSE"
    'Websocket'="$mod/github.com/coder/websocket@v1.8.17/LICENSE.txt"
    'Purego'="$mod/github.com/ebitengine/purego@v0.11.3/LICENSE"
    'OpenH264'="$deps/BINARY_LICENSE.txt"
    'Opus'="$deps/usr/share/doc/libopus0/copyright"
    'REFERENCE'='stock/licenses/REFERENCE.txt'
    'COMPONENTS'='stock/licenses/COMPONENTS.txt'
}
foreach ($k in $licenseFiles.Keys){Copy-Item -LiteralPath $licenseFiles[$k] -Destination "$dest/licenses/$k.txt" -Force}
Invoke-CheckedGo version -m "$dest/bin/remoteplay" | Select-Object -Skip 1 | Set-Content "$dest/licenses/GoModules.txt" -Encoding utf8NoBOM
$files=@('config.json','icon.png','launch.sh','bin/remoteplay','lib/libopus.so','lib/libopenh264.so','licenses/GoModules.txt')+@($licenseFiles.Keys|ForEach-Object{"licenses/$_.txt"})
$files=$files|Sort-Object
$files | ForEach-Object { (Get-FileHash "$dest/$_").Hash.ToLowerInvariant()+"  "+$_ } | Set-Content "$dest/SHA256SUMS.txt" -Encoding utf8NoBOM
$zipPath=Join-Path $PSScriptRoot 'dist/RemotePlay-TG5040-preview.zip'
$stream=[IO.File]::Open($zipPath,[IO.FileMode]::Create)
$zip=[IO.Compression.ZipArchive]::new($stream,[IO.Compression.ZipArchiveMode]::Create)
try {
    foreach($path in ($files+@('SHA256SUMS.txt'))){
        $entry=$zip.CreateEntry("Apps/RemotePlay/$path")
        if($path -in 'bin/remoteplay','launch.sh'){$entry.ExternalAttributes=0x81ed0000}
        $entry.LastWriteTime=[DateTimeOffset]::new(2026,12,24,0,0,0,[TimeSpan]::Zero)
        $inputFile=[IO.File]::OpenRead("$dest/$path")
        $outputFile=$entry.Open()
        try{$inputFile.CopyTo($outputFile)}finally{$inputFile.Dispose();$outputFile.Dispose()}
    }
} finally {$zip.Dispose();$stream.Dispose()}
$check=[IO.Compression.ZipFile]::OpenRead($zipPath)
try{
    foreach($entry in $check.Entries){
        $item=$entry.Open()
        try{$hash=[Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($item))}finally{$item.Dispose()}
        Confirm-FileDigest ("$PSScriptRoot/dist/"+$entry.FullName) $hash
    }
    "Verified $($check.Entries.Count) archive entries"
}finally{$check.Dispose()}
Get-FileHash -LiteralPath $zipPath | Format-List Hash,Path
