# YAR

Умный помощник для конспектирования встреч.

## Сборка и миграции

```sh
task migrate:up       # Применить миграции
task migrate:version  # Показать текущую версию
task migrate:down     # Откатить последнюю миграцию; возможно удаление данных
task build            # Собрать CLI
```

## Основные команды

Запустите worker в отдельном терминале:

```sh
./yar worker
```

В другом терминале:

```sh
./yar --user-id alice start                          # Создать пользователя
./yar --user-id alice load testdata/meeting.txt       # Загрузить встречу
./yar --user-id alice list                           # Список встреч
./yar --user-id alice status 1                       # Статус обработки
./yar --user-id alice get 1                          # Транскрипция и выжимка
./yar --user-id alice find 'пятницы'                  # Поиск по встречам
./yar --user-id alice chat 1 'Что решили?'           # Вопрос по встрече
./yar --user-id alice retry 1                        # Повторить неуспешную задачу
```

`1` - это ID загруженной встречи.
