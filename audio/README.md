# Звук в Bombasters

Стандартная сборка включает процедурные WAV-эффекты из `web/public/sfx/`.
Громкость эффектов можно изменить в меню или во время боя.

## Свой саундтрек

1. Поместите разрешённые к использованию файлы MP3, Ogg или WAV в
   `web/public/music/battle/`. В имени файла используйте латиницу, цифры,
   дефис или знак подчёркивания.
2. Создайте `audio/custom-battle-music.json`. Укажите фактическую
   длительность каждого трека и подходящую громкость:

   ```json
   {
     "default_level": 60,
     "tracks": [
       {
         "output": "my-track.ogg",
         "default_gain_db": -18,
         "start_seconds": 0,
         "end_seconds": 45
       }
     ]
   }
   ```

3. Соберите клиент с `VITE_BOMBERS_AUDIO_SET=custom-music npm --prefix web run build`.
   Для Docker укажите `BOMBERS_AUDIO_SET=custom-music` в Compose env-файле
   или аргументе сборки. В бою порядок треков перемешивается,
   а громкость музыки и эффектов регулируется отдельно.

Сборка добавляет только записи, перечисленные в плейлисте. Плейлист и
звуковые файлы хранятся вне Git.

## Дополнительный набор

Отдельный набор эффектов и саундтрек описаны в
[манифесте эффектов](local-selected.json) и [манифесте музыки](battle-music.json).
Если у вас есть разрешённая копия, поместите файлы с указанными именами в
`web/public/sfx/local-selected/` и `web/public/music/battle/` соответственно.
Выберите `extended` вместо `custom-music`. Сборка проверяет размер и SHA-256
каждой записи.

Дополнительные эффекты созданы ElevenLabs Sound Effects v3 через Wiro.
Часть эффектов прошла сведение. Музыка создана Eleven Music.
[Условия ElevenLabs Sound Effects](https://elevenlabs.io/creative-terms),
[Eleven Music](https://elevenlabs.io/music-terms) и
[Wiro](https://wiro.ai/agreement/terms-of-service).
