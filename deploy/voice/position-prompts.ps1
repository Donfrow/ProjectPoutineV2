# Offline, fixed vocabulary for the private loopback queue announcement.
$ErrorActionPreference="Stop"
Add-Type -AssemblyName System.Speech
$dir=[IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../../cmd/voicewatch/position'))
[void][IO.Directory]::CreateDirectory($dir)
$clips=@{position='Your position in line is';wait='Estimated wait, about';minute='minute';minutes='minutes';hundred='hundred';thousand='thousand';under='less than one minute'}
foreach($i in (1..19)+@(20,30,40,50,60,70,80,90)){
 $clips[[string]$i]=[string]$i
}
$format=[System.Speech.AudioFormat.SpeechAudioFormatInfo]::new([System.Speech.AudioFormat.EncodingFormat]::ULaw,8000,8,1,8000,1,[byte[]]@())
$s=[System.Speech.Synthesis.SpeechSynthesizer]::new()
try {
 $s.SelectVoice('Microsoft Zira Desktop')
 $s.Rate=1
 foreach($name in $clips.Keys){
  $m=[IO.MemoryStream]::new()
  $s.SetOutputToAudioStream($m,$format)
  $s.Speak($clips[$name])
  $s.SetOutputToNull()
  $raw=$m.ToArray()
  $m.Dispose()
  if($raw.Length -lt 800 -or $raw.Length -gt 24000){throw "Invalid speech clip $name"}
  $end=$raw.Length-1
  while($end -gt 0 -and ($raw[$end] -band 127) -gt 120){$end--}
  if($end -lt 700){throw "Silent clip $name"}
  $end=[math]::Min($raw.Length-1,$end+400)
  [IO.File]::WriteAllBytes((Join-Path $dir ($name+'.PCMU')),[byte[]]$raw[0..$end])
 }
} finally {$s.Dispose()}
