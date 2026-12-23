package assistant

import (
	generated "github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/generated"
	"github.com/swarm-deploy/swarm-deploy/internal/entrypoints/webserver/httpresponse"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/assistant/domain"
)

func fromGeneratedAssistantContexts(refs generated.AssistantMessageContexts) []domain.MessageContext {
	if len(refs) == 0 {
		return nil
	}
	contexts := make([]domain.MessageContext, len(refs))
	for i, ref := range refs {
		switch ref.Type {
		case generated.AssistantContextStackAssistantMessageContext:
			params := ref.AssistantContextStack.Params
			contexts[i] = domain.NewMessageContext(domain.StackContextParams{
				Stack: params.Stack,
			})
		case generated.AssistantContextServiceAssistantMessageContext:
			params := ref.AssistantContextService.Params
			contexts[i] = domain.NewMessageContext(domain.ServiceContextParams{
				Stack:   params.Stack,
				Service: params.Service,
			})
		case generated.AssistantContextDeploymentAssistantMessageContext:
			params := ref.AssistantContextDeployment.Params
			contexts[i] = domain.NewMessageContext(domain.DeploymentContextParams{
				DeploymentID: params.DeploymentID,
				AttemptID:    params.AttemptID.Value,
			})
		case generated.AssistantContextCommitAssistantMessageContext:
			contexts[i] = domain.NewMessageContext(domain.CommitContextParams{Commit: ref.AssistantContextCommit.Params.Commit})
		case generated.AssistantContextAlertAssistantMessageContext:
			params := ref.AssistantContextAlert.Params
			contexts[i] = domain.NewMessageContext(domain.AlertContextParams{
				AlertID: params.AlertID,
			})
		case generated.AssistantContextNodeAssistantMessageContext:
			params := ref.AssistantContextNode.Params
			contexts[i] = domain.NewMessageContext(domain.NodeContextParams{
				NodeID: params.NodeID,
			})
		case generated.AssistantContextTaskAssistantMessageContext:
			params := ref.AssistantContextTask.Params
			contexts[i] = domain.NewMessageContext(domain.TaskContextParams{
				TaskID: params.TaskID,
			})
		case generated.AssistantContextSecretAssistantMessageContext:
			params := ref.AssistantContextSecret.Params
			contexts[i] = domain.NewMessageContext(domain.SecretContextParams{
				SecretName: params.SecretName,
			})
		case generated.AssistantContextNetworkAssistantMessageContext:
			params := ref.AssistantContextNetwork.Params
			contexts[i] = domain.NewMessageContext(domain.NetworkContextParams{
				NetworkName: params.NetworkName,
			})
		case generated.AssistantContextPageAssistantMessageContext:
			params := ref.AssistantContextPage.Params
			contexts[i] = domain.NewMessageContext(domain.PageContextParams{
				Page: domain.ContextPage(params.Page),
			})
		}
	}
	return contexts
}

func toGeneratedAssistantContexts(contexts []domain.MessageContext) generated.AssistantMessageContexts {
	var refs generated.AssistantMessageContexts
	for _, ref := range contexts {
		var generatedRef generated.AssistantMessageContext
		switch params := ref.Params().(type) {
		case domain.StackContextParams:
			generatedRef.SetAssistantContextStack(generated.AssistantContextStack{
				Type: generated.AssistantContextStackTypeStack,
				Params: generated.AssistantContextStackParams{
					Stack: params.Stack,
				},
			})
		case domain.ServiceContextParams:
			generatedRef.SetAssistantContextService(generated.AssistantContextService{
				Type: generated.AssistantContextServiceTypeService,
				Params: generated.AssistantContextServiceParams{
					Stack:   params.Stack,
					Service: params.Service,
				},
			})
		case domain.DeploymentContextParams:
			generatedRef.SetAssistantContextDeployment(generated.AssistantContextDeployment{
				Type: generated.AssistantContextDeploymentTypeDeployment,
				Params: generated.AssistantContextDeploymentParams{
					DeploymentID: params.DeploymentID,
					AttemptID:    httpresponse.OptString(params.AttemptID),
				},
			})
		case domain.CommitContextParams:
			generatedRef.SetAssistantContextCommit(generated.AssistantContextCommit{
				Type:   generated.AssistantContextCommitTypeCommit,
				Params: generated.AssistantContextCommitParams{Commit: params.Commit},
			})
		case domain.AlertContextParams:
			generatedRef.SetAssistantContextAlert(generated.AssistantContextAlert{
				Type: generated.AssistantContextAlertTypeAlert,
				Params: generated.AssistantContextAlertParams{
					AlertID: params.AlertID,
				},
			})
		case domain.NodeContextParams:
			generatedRef.SetAssistantContextNode(generated.AssistantContextNode{
				Type: generated.AssistantContextNodeTypeNode,
				Params: generated.AssistantContextNodeParams{
					NodeID: params.NodeID,
				},
			})
		case domain.TaskContextParams:
			generatedRef.SetAssistantContextTask(generated.AssistantContextTask{
				Type: generated.AssistantContextTaskTypeTask,
				Params: generated.AssistantContextTaskParams{
					TaskID: params.TaskID,
				},
			})
		case domain.SecretContextParams:
			generatedRef.SetAssistantContextSecret(generated.AssistantContextSecret{
				Type: generated.AssistantContextSecretTypeSecret,
				Params: generated.AssistantContextSecretParams{
					SecretName: params.SecretName,
				},
			})
		case domain.NetworkContextParams:
			generatedRef.SetAssistantContextNetwork(generated.AssistantContextNetwork{
				Type: generated.AssistantContextNetworkTypeNetwork,
				Params: generated.AssistantContextNetworkParams{
					NetworkName: params.NetworkName,
				},
			})
		case domain.PageContextParams:
			generatedRef.SetAssistantContextPage(generated.AssistantContextPage{
				Type: generated.AssistantContextPageTypePage,
				Params: generated.AssistantContextPageParams{
					Page: generated.AssistantContextPageParamsPage(params.Page),
				},
			})
		default:
			continue
		}
		refs = append(refs, generatedRef)
	}
	return refs
}
