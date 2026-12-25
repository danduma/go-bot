package host

import "kami/internal/executor"

func boundProgram(access executor.Access, environment []string, name string, arguments ...string) (*executor.Program, error) {
	return executor.Builder{}.Program(access, environment, name, arguments...)
}
