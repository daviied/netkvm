; NetKVM client installer (Inno Setup 6)
#ifndef MyAppVersion
  #define MyAppVersion "0.0.0"
#endif
#define TaskName "NetKVM Client"

[Setup]
AppId={{7B1E5C2A-4D4B-4E7E-9A51-6C0F1E2D3A4B}
AppName=NetKVM Client
AppVersion={#MyAppVersion}
AppPublisher=daviied
AppPublisherURL=https://github.com/daviied/netkvm
DefaultDirName={autopf}\NetKVM
DefaultGroupName=NetKVM
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputBaseFilename=NetKVM-Client-{#MyAppVersion}-windows-x64-setup
OutputDir=..\..\dist
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
UninstallDisplayIcon={app}\netkvm-client.exe
CloseApplications=force

[Files]
Source: "..\..\dist\netkvm-client.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
; Starts through the scheduled task so it runs elevated without a UAC prompt
; (needed to control admin windows and to attach USB/IP devices).
Name: "{group}\NetKVM Client"; Filename: "{sys}\schtasks.exe"; Parameters: "/Run /TN ""{#TaskName}"""; IconFilename: "{app}\netkvm-client.exe"; Flags: runminimized
Name: "{group}\Uninstall NetKVM Client"; Filename: "{uninstallexe}"

[Run]
Filename: "{sys}\schtasks.exe"; Parameters: "/Create /F /TN ""{#TaskName}"" /TR ""'{app}\netkvm-client.exe'"" /SC ONLOGON /RL HIGHEST /IT"; Flags: runhidden; StatusMsg: "Registering autostart task..."
Filename: "{sys}\schtasks.exe"; Parameters: "/Run /TN ""{#TaskName}"""; Flags: runhidden nowait postinstall; Description: "Start NetKVM Client now"

[UninstallRun]
Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM netkvm-client.exe"; Flags: runhidden; RunOnceId: "Kill"
Filename: "{sys}\schtasks.exe"; Parameters: "/Delete /F /TN ""{#TaskName}"""; Flags: runhidden; RunOnceId: "DelTask"
