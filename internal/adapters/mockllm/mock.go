package mockllm

import "context"

type Mock struct{}

func (Mock) Summarize(ctx context.Context, _ string) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	return "Демонстрационная выжимка: обсуждены вопросы встречи и следующие шаги.", nil
}
func (Mock) Answer(ctx context.Context, _, _ string) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	return "Демонстрационный ответ: обратитесь к транскрипции встречи за подробностями.", nil
}
