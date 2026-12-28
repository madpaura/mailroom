; Take back what "Open e-mail links with Mailroom" wrote. Mail is never touched.
!macro customUnInstall
  ${ifNot} ${isUpdated}
    DeleteRegValue HKCU "Software\RegisteredApplications" "Mailroom"
    DeleteRegKey HKCU "Software\Mailroom"
    DeleteRegKey HKCU "Software\Classes\Mailroom.mailto"
    DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "io.github.madpaura.mailroom"
    DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "electron.app.Mailroom"
  ${endIf}
!macroend
