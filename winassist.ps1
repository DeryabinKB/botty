param($d)
# Fixed script for /api/win-assist. Input arrives as JSON data ($d), never as code.
# Fail() messages are shown to the user; entered values are never echoed back.
$ErrorActionPreference = 'Stop'
function Fail([string]$m) { throw ('ZH:' + $m) }
$secret = '(?i)\bпарол|\bpass(word|wd|code|phrase)?\b|\bpin\b|пин-?код|\bсекрет|\bsecret|\btoken|\bтокен|\bключ|\bapi.?key|\bcvv|\bcvc|номер карты|card number|код подтвержд|одноразов|\botp\b|\b2fa\b|seed|мнемон|recovery|\bвосстановлени'
$denyTitle = '(?i)контроль учетных записей|контроль учётных записей|user account control|безопасность windows|windows security|credential'
$denyProc = '^(consent|CredentialUIBroker|LogonUI|lsass|SecHealthUI|KeePass\w*|1Password|Bitwarden|Dashlane|NordPass)$'

function UiRoot {
  Add-Type -AssemblyName UIAutomationClient
  Add-Type -AssemblyName UIAutomationTypes
  $r = [Windows.Automation.AutomationElement]::FromHandle([IntPtr][long]$d.hwnd)
  if (-not $r) { Fail 'Окно не отвечает на UI Automation.' }
  $p = Get-Process -Id $r.Current.ProcessId -ErrorAction SilentlyContinue
  if (-not $p -or $p.ProcessName -match $denyProc -or "$($r.Current.Name)" -match $denyTitle) {
    Fail 'Это окно безопасности, учётных данных или паролей. С ним не работаю.'
  }
  $r
}

function Items($root) {
  $A = [Windows.Automation.AutomationElement]
  $conds = [Windows.Automation.Condition[]]@(foreach ($t in 'Button','Edit','CheckBox','RadioButton','MenuItem','Hyperlink','TabItem','ListItem','SplitButton') {
    [Windows.Automation.PropertyCondition]::new($A::ControlTypeProperty, [Windows.Automation.ControlType]::$t)
  })
  $all = $root.FindAll([Windows.Automation.TreeScope]::Descendants, ([Windows.Automation.OrCondition]::new($conds)))
  $n = 0
  foreach ($e in $all) {
    if ($n -ge 300) { if ($d.op -eq 'ui_list') { break } else { Fail 'Слишком много элементов для однозначного выбора.' } }
    try { $c = $e.Current } catch { continue }
    if ($c.IsOffscreen) { continue }
    $name = "$($c.Name)".Trim()
    if (-not $name -or $name.Length -gt 200) { continue }
    $n++
    [pscustomobject]@{ e = $e; name = $name; kind = ($c.ControlType.ProgrammaticName -replace '^ControlType\.', '');
      enabled = [bool]$c.IsEnabled; blocked = ([bool]$c.IsPassword -or $name -match $secret) }
  }
}

function Pick($root, [string]$kindFilter) {
  $hits = @(Items $root | Where-Object { $_.name -eq [string]$d.name -and (-not $kindFilter -or $_.kind -eq $kindFilter) })
  if ($hits.Count -eq 0) { Fail 'Элемент с таким названием не найден. Обнови список элементов.' }
  if ($hits.Count -gt 1) { Fail ('Элементов с таким названием несколько (' + $hits.Count + '). Действие отменено.') }
  $h = $hits[0]
  if ($h.blocked) { Fail 'Это поле или кнопка для пароля или секрета. Не трогаю.' }
  if (-not $h.enabled) { Fail 'Элемент сейчас недоступен (серый).' }
  $h
}

function Pattern($e, $p) { $o = $null; if ($e.TryGetCurrentPattern($p, [ref]$o)) { $o } else { $null } }

switch ([string]$d.op) {
  'ui_list' {
    $root = UiRoot
    $list = @(Items $root | ForEach-Object {
      $x = @{ name = $_.name; kind = $_.kind; enabled = $_.enabled }
      if ($_.blocked) { $x.blocked = $true }
      elseif ($_.kind -eq 'Edit') { $v = Pattern $_.e ([Windows.Automation.ValuePattern]::Pattern); $x.readonly = (-not $v -or $v.Current.IsReadOnly) }
      $x
    })
    @{ items = $list; truncated = ($list.Count -ge 300) }
  }
  'ui_invoke' {
    $h = Pick (UiRoot) ([string]$d.kind)
    if ($h.kind -eq 'Edit') { Fail 'Это поле ввода, а не кнопка.' }
    $done = $null
    if ($o = Pattern $h.e ([Windows.Automation.InvokePattern]::Pattern)) { $o.Invoke(); $done = 'invoke' }
    elseif ($o = Pattern $h.e ([Windows.Automation.TogglePattern]::Pattern)) { $o.Toggle(); $done = 'toggle' }
    elseif ($o = Pattern $h.e ([Windows.Automation.SelectionItemPattern]::Pattern)) { $o.Select(); $done = 'select' }
    elseif ($o = Pattern $h.e ([Windows.Automation.ExpandCollapsePattern]::Pattern)) { $o.Expand(); $done = 'expand' }
    else { Fail 'Этот элемент нельзя нажать через UI Automation.' }
    @{ ok = $true; name = $h.name; kind = $h.kind; action = $done }
  }
  'ui_set' {
    $h = Pick (UiRoot) 'Edit'
    $v = Pattern $h.e ([Windows.Automation.ValuePattern]::Pattern)
    if (-not $v -or $v.Current.IsReadOnly) { Fail 'Поле только для чтения или не принимает текст.' }
    $v.SetValue([string]$d.value)
    @{ ok = $true; name = $h.name }
  }
  { $_ -like 'audio_*' } {
    Add-Type -TypeDefinition @'
using System;using System.Collections.Generic;using System.Runtime.InteropServices;
namespace ZhA{
[StructLayout(LayoutKind.Sequential)]public struct PK{public Guid f;public int p;}
[StructLayout(LayoutKind.Explicit)]public struct PV{[FieldOffset(0)]public short vt;[FieldOffset(8)]public IntPtr p;[FieldOffset(16)]public long x;}
[ComImport,Guid("A95664D2-9614-4F35-A746-DE8DB63617E6"),InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]interface IEn{void Enum(int flow,int mask,out ICol c);void Def(int flow,int role,out IDev d);}
[ComImport,Guid("0BD7A1BE-7A1A-44DB-8397-CC5392387B5E"),InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]interface ICol{void Count(out int n);void Item(int i,out IDev d);}
[ComImport,Guid("D666063F-1587-4E43-81F1-B948E807363F"),InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]interface IDev{void Activate(ref Guid iid,int ctx,IntPtr p,[MarshalAs(UnmanagedType.IUnknown)]out object o);void Store(int a,out IPS s);void Id([MarshalAs(UnmanagedType.LPWStr)]out string id);}
[ComImport,Guid("886d8eeb-8cf2-4446-8d02-cdba1dbdcf99"),InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]interface IPS{void Count(out int n);void At(int i,out PK k);void Get(ref PK k,out PV v);}
[ComImport,Guid("5CDF2C82-841E-4546-9722-0CF74078229A"),InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]interface IVol{void r0();void r1();void r2();void r3();void SetScalar(float v,ref Guid g);void r5();void GetScalar(out float v);void r7();void r8();void r9();void r10();void SetMute([MarshalAs(UnmanagedType.Bool)]bool m,ref Guid g);void GetMute([MarshalAs(UnmanagedType.Bool)]out bool m);}
[ComImport,Guid("F8679F50-850A-41CF-9C72-430F290290C8"),InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]interface IPC{void r0();void r1();void r2();void r3();void r4();void r5();void r6();void r7();void r8();void r9();void SetDef([MarshalAs(UnmanagedType.LPWStr)]string id,int role);}
[ComImport,Guid("BCDE0395-E52F-467C-8E3D-C4579291692E")]class MMDE{}
[ComImport,Guid("870AF99C-171D-4F9E-AF0D-E63DF40C2BC9")]class PCC{}
public class Dev{public string Id{get;set;}public string Name{get;set;}public int Volume{get;set;}public bool Muted{get;set;}public bool Default{get;set;}}
public static class Audio{
 [DllImport("ole32.dll")]static extern int PropVariantClear(ref PV v);
 static IEn En(){return (IEn)new MMDE();}
 static string Name(IDev d){IPS s;d.Store(0,out s);PK k=new PK();k.f=new Guid("a45c254e-df1c-4efd-8020-67d146a850e0");k.p=14;PV v;s.Get(ref k,out v);string n=v.vt==31?Marshal.PtrToStringUni(v.p):"";PropVariantClear(ref v);return n;}
 static IVol Vol(IDev d){Guid g=typeof(IVol).GUID;object o;d.Activate(ref g,23,IntPtr.Zero,out o);return (IVol)o;}
 static string DefId(IEn e){try{IDev d;e.Def(0,0,out d);string id;d.Id(out id);return id;}catch{return "";}}
 static IDev Find(string id){var e=En();ICol c;e.Enum(0,1,out c);int n;c.Count(out n);for(int i=0;i<n;i++){IDev d;c.Item(i,out d);string x;d.Id(out x);if(x==id)return d;}return null;}
 public static List<Dev> List(){var e=En();string def=DefId(e);ICol c;e.Enum(0,1,out c);int n;c.Count(out n);var r=new List<Dev>();
  for(int i=0;i<n;i++){IDev d;c.Item(i,out d);string id;d.Id(out id);var x=new Dev();x.Id=id;x.Name=Name(d);x.Default=id==def;
   try{var v=Vol(d);float f;v.GetScalar(out f);bool m;v.GetMute(out m);x.Volume=(int)Math.Round(f*100);x.Muted=m;}catch{}r.Add(x);}return r;}
 public static bool SetVolume(string id,int level){var d=Find(id);if(d==null)return false;var v=Vol(d);Guid g=Guid.Empty;v.SetScalar(level/100f,ref g);if(level>0)v.SetMute(false,ref g);return true;}
 public static bool SetDefault(string id){if(Find(id)==null)return false;var p=(IPC)new PCC();for(int r=0;r<3;r++)p.SetDef(id,r);return true;}
}}
'@
    $devs = @([ZhA.Audio]::List() | ForEach-Object { @{ id = $_.Id; name = $_.Name; volume = $_.Volume; muted = $_.Muted; default = $_.Default } })
    if ($d.op -eq 'audio_list') { @{ devices = $devs }; break }
    $id = [string]$d.device
    if (-not $id) { $id = @($devs | Where-Object { $_.default })[0].id }
    if (-not $id -or -not @($devs | Where-Object { $_.id -eq $id }).Count) { Fail 'Аудиовыход не найден или отключён. Обнови список.' }
    if ($d.op -eq 'audio_volume') { $ok = [ZhA.Audio]::SetVolume($id, [int]$d.level) }
    elseif ($d.op -eq 'audio_default') { $ok = [ZhA.Audio]::SetDefault($id) }
    else { Fail 'Неизвестное действие со звуком.' }
    if (-not $ok) { Fail 'Аудиовыход пропал во время действия.' }
    $now = @([ZhA.Audio]::List() | Where-Object { $_.Id -eq $id })[0]
    if (-not $now -or ($d.op -eq 'audio_default' -and -not $now.Default)) { Fail 'Windows не подтвердила смену выхода.' }
    @{ ok = $true; name = $now.Name; volume = $now.Volume; muted = $now.Muted; default = $now.Default }
  }
  'load' {
    $sec = [math]::Max(1, [math]::Min(10, [int]$d.seconds))
    $cores = [Environment]::ProcessorCount
    function Snap { $h = @{}; foreach ($p in [Diagnostics.Process]::GetProcesses()) { try { $h[$p.Id] = @($p.ProcessName, $p.TotalProcessorTime.Ticks, $p.WorkingSet64) } catch { $h[$p.Id] = @($p.ProcessName, $null, $p.WorkingSet64) } }; $h }
    function Raw { Get-CimInstance Win32_PerfRawData_PerfOS_Processor -Filter "Name='_Total'" }
    $r1 = Raw; $s1 = Snap; $sw = [Diagnostics.Stopwatch]::StartNew()
    Start-Sleep -Milliseconds ($sec * 1000)
    $r2 = Raw; $s2 = Snap; $el = $sw.Elapsed.Ticks
    $dt = [double]($r2.Timestamp_Sys100NS - $r1.Timestamp_Sys100NS)
    $total = if ($dt -gt 0) { [math]::Round([math]::Max(0, [math]::Min(100, 100 * (1 - ($r2.PercentProcessorTime - $r1.PercentProcessorTime) / $dt))), 1) } else { $null }
    $g = @{}
    foreach ($id in $s2.Keys) {
      $b = $s2[$id]; if ($id -eq 0) { continue }
      if (-not $g.ContainsKey($b[0])) { $g[$b[0]] = @{ name = $b[0]; cpu = 0.0; mem = 0L; n = 0 } }
      $x = $g[$b[0]]; $x.n++; $x.mem += $b[2]
      $a = $s1[$id]
      if ($a -and $a[0] -eq $b[0] -and $null -ne $a[1] -and $null -ne $b[1]) { $x.cpu += 100.0 * ($b[1] - $a[1]) / ($el * $cores) }
    }
    $fmt = { @{ name = $_.name; cpu = [math]::Round($_.cpu, 1); memMB = [math]::Round($_.mem / 1048576); count = $_.n } }
    $os = Get-CimInstance Win32_OperatingSystem
    @{ seconds = $sec; cores = $cores; cpuTotal = $total
       memTotalGB = [math]::Round($os.TotalVisibleMemorySize / 1048576, 1); memFreeGB = [math]::Round($os.FreePhysicalMemory / 1048576, 1)
       topCpu = @($g.Values | Sort-Object { $_.cpu } -Descending | Select-Object -First 8 | ForEach-Object $fmt)
       topMem = @($g.Values | Sort-Object { $_.mem } -Descending | Select-Object -First 8 | ForEach-Object $fmt) }
  }
  'apps' {
    if (-not (Get-Command Get-StartApps -ErrorAction SilentlyContinue)) { Fail 'В этой Windows нет Get-StartApps.' }
    $q = [Management.Automation.WildcardPattern]::Escape(([string]$d.query).Trim())
    $all = @(Get-StartApps | Where-Object { -not $q -or $_.Name -like "*$q*" } | Sort-Object Name)
    @{ total = $all.Count; apps = @($all | Select-Object -First 60 | ForEach-Object { @{ name = $_.Name; id = $_.AppID } }) }
  }
  default { Fail 'Неизвестное действие.' }
}
