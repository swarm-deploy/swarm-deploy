package llm

// Tool contains only the function data sent to the model.
type Tool struct {
	// Name identifies the function to call.
	Name string
	// Description explains the function to the model.
	Description string
	// ParametersJSONSchema describes the function arguments.
	ParametersJSONSchema any
}
