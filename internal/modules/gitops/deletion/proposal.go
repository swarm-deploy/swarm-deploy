package deletion

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/githosting"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/gitops/git"
	"go.yaml.in/yaml/v3"
)

func safePath(name string) bool {
	return fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, "\\:\x00\r\n") &&
		!slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool { return strings.EqualFold(part, ".git") })
}

// Proposal always opens a fresh write checkout. No request exists as a side effect of publication.
func (s *Service) Proposal(ctx context.Context, stack, action, expected, author string) (Plan, error) {
	spec := s.cfg.Spec.GitOps
	fileName := path.Clean(spec.Stacks.File)
	if !safePath(fileName) || slices.Contains(strings.Split(spec.Stacks.File, "/"), "..") {
		return Plan{}, ErrProposal
	}
	write, token := spec.Git.ForPush()
	repo, hosting, err := githosting.ResolvePushRepository(write.Repository, token)
	if err != nil {
		return Plan{}, ErrProposal
	}
	file, err := git.OpenProposalFile(ctx, write, s.cfg.Spec.DataDir, fileName)
	if err != nil {
		return Plan{}, ErrProposal
	}
	defer file.Close(ctx)
	p := Plan{Stack: stack, Status: "preview", Files: []string{fileName}, CanOpenPR: hosting != nil}
	updated, digest, err := editStacks(file, &p, path.Clean(spec.Networks.File))
	if err != nil {
		return Plan{}, err
	}
	if err = s.bindPreview(ctx, &p, digest, write); err != nil {
		return Plan{}, err
	}
	if action == "" {
		return p, nil
	}
	if expected != p.Fingerprint || action != "branch" && (action != "pull_request" || hosting == nil) {
		return Plan{}, ErrConflict
	}
	return publish(ctx, p, file, updated, action, author, write, repo, hosting)
}

func (s *Service) bindPreview(ctx context.Context, p *Plan, digest string, write config.GitSpec) error {
	stack := p.Stack
	p.acceptedRevision = s.currentRevision()
	idx := slices.IndexFunc(s.stacks.Stacks(), func(x config.StackSpec) bool { return x.Name == stack })
	if p.acceptedRevision == "" || idx < 0 {
		return ErrTarget
	}
	rt, err := s.runtime.Read(ctx)
	if err != nil {
		return err
	}
	st, ok := rt.Stacks[stack]
	if !ok || st.Accepted != s.source {
		return ErrTarget
	}
	if err = s.inventory(ctx, p, st.ID); err != nil {
		return ErrInventory
	}
	if s.currentRevision() != p.acceptedRevision {
		return ErrConflict
	}
	p.Fingerprint = fingerprint(
		s.source,
		st.ID,
		digest,
		p.Files,
		p.Resources,
		p.Blockers,
		git.RepositoryIdentifier(write.Repository),
		write.Branch,
	)
	return nil
}

func publish(
	ctx context.Context,
	p Plan,
	file *git.ProposalFile,
	updated []byte,
	action, author string,
	write config.GitSpec,
	repo githosting.RepositoryReference,
	hosting githosting.ChangeRequestCreator,
) (Plan, error) {
	stack := p.Stack
	branch, err := git.NewProposalBranch("remove-stack", stack)
	if err != nil {
		return Plan{}, ErrProposal
	}
	title := "chore: remove stack " + stack
	if _, err = file.Push(ctx, branch, title, author, updated, p.Files[1:]...); err != nil {
		return Plan{}, ErrProposal
	}
	p.Branch, p.URL, p.Status = branch, repo.BranchURL(branch), "published"
	p.BranchURL = p.URL
	if action == "pull_request" {
		pr, prErr := hosting.CreateChangeRequest(
			ctx,
			repo,
			write.Branch,
			branch,
			title,
			"Swarm resources remain until a separate confirmation after sync.",
		)
		if prErr != nil {
			p.LastError = "pr_failed"
		} else {
			p.URL = pr.URL
			p.PullRequestURL, p.PullRequestNumber = pr.URL, pr.Number
		}
	}
	return p, nil
}

func editStacks(file *git.ProposalFile, p *Plan, networks string) ([]byte, string, error) {
	stacks, err := config.ParseStacks(file.Original, p.Files[0])
	if err != nil || config.ValidateStacks(stacks) != nil {
		return nil, "", ErrProposal
	}
	idx := slices.IndexFunc(stacks, func(x config.StackSpec) bool { return x.Name == p.Stack })
	if idx < 0 {
		return nil, "", ErrConflict
	}

	updated, err := withoutStack(file.Original, stacks, idx, p.Files[0])
	if err != nil {
		return nil, "", ErrProposal
	}
	return composeChanges(file, p, networks, stacks, idx, updated)
}

func withoutStack(original []byte, stacks []config.StackSpec, idx int, filename string) ([]byte, error) {
	doc, ok := singleDocument(original)
	if !ok {
		return nil, ErrProposal
	}
	list := doc.Content[0]
	if list.Kind == yaml.MappingNode {
		for i := 0; i < len(list.Content); i += 2 {
			if list.Content[i].Value == "stacks" {
				list = list.Content[i+1]
				break
			}
		}
	}
	if list.Kind != yaml.SequenceNode || len(list.Content) != len(stacks) {
		return nil, ErrProposal
	}
	list.Content = slices.Delete(list.Content, idx, idx+1)
	updated, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, ErrProposal
	}
	remaining, err := config.ParseStacks(updated, filename)
	if err != nil || config.ValidateStacks(remaining) != nil ||
		!slices.EqualFunc(
			remaining,
			slices.Delete(slices.Clone(stacks), idx, idx+1),
			func(a, b config.StackSpec) bool { return reflect.DeepEqual(a, b) },
		) {
		return nil, ErrProposal
	}
	return updated, nil
}

func composeChanges(
	file *git.ProposalFile,
	p *Plan,
	networks string,
	stacks []config.StackSpec,
	idx int,
	updated []byte,
) ([]byte, string, error) {
	target := stacks[idx]
	name := path.Clean(target.ComposeFile)
	if !safePath(name) {
		return nil, "", ErrProposal
	}
	p.Diff = stackDiff(target)
	exclusive := name != networks && name != p.Files[0]
	inputs := []string{fingerprint(file.Original, updated)}
	for i, st := range stacks {
		other := path.Clean(st.ComposeFile)
		if !safePath(other) || slices.Contains(strings.Split(st.ComposeFile, "/"), "..") {
			return nil, "", ErrProposal
		}
		raw, err := file.Read(other)
		if err != nil {
			exclusive = false
			continue
		}
		inputs = append(inputs, fingerprint(other, raw))
		if i != idx && other == name || referencesFile(raw, other, name) {
			exclusive = false
		}
	}
	if exclusive {
		p.Files = append(p.Files, name)
	} else {
		p.Note = "compose_retained"
	}
	return updated, fingerprint(inputs), nil
}

func stackDiff(target config.StackSpec) string {
	var diff strings.Builder
	fmt.Fprintf(&diff, "- - name: %q\n-   composeFile: %q", target.Name, target.ComposeFile)
	policy := target.Sync.Policy
	if policy.Prune != nil || policy.SelfHeal != nil {
		diff.WriteString("\n-   sync:\n-     policy:")
		if policy.Prune != nil {
			fmt.Fprintf(&diff, "\n-       prune: %t", *policy.Prune)
		}
		if policy.SelfHeal != nil {
			fmt.Fprintf(&diff, "\n-       selfHeal: %t", *policy.SelfHeal)
		}
	}
	return diff.String()
}

func singleDocument(raw []byte) (yaml.Node, bool) {
	var doc, extra yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if dec.Decode(&doc) != nil || len(doc.Content) != 1 || dec.Decode(&extra) != io.EOF {
		return yaml.Node{}, false
	}
	return doc, true
}

// Check reference-bearing YAML fields without resolving or disclosing their contents.
func referencesFile(raw []byte, from, target string) bool {
	doc, ok := singleDocument(raw)
	if !ok || doc.Content[0].Kind != yaml.MappingNode {
		return true
	}
	root := doc.Content[0]
	services := false
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value == "services" && root.Content[i+1].Kind == yaml.MappingNode {
			services = true
		}
	}
	if !services {
		return true
	}
	return referencesNode(root, from, target, false)
}

func referencesNode(n *yaml.Node, from, target string, ref bool) bool {
	if n.Kind == yaml.AliasNode {
		return true
	}
	if n.Kind == yaml.ScalarNode && ref {
		source, _, _ := strings.Cut(n.Value, ":")
		return strings.ContainsAny(source, "$\\") || path.Clean(source) == target ||
			path.Join(path.Dir(from), source) == target
	}
	for i := 0; i < len(n.Content); i++ {
		check := ref
		if n.Kind == yaml.MappingNode {
			switch n.Content[i].Value {
			case "volumes":
				if bindIncludes(n.Content[i+1], from, target) {
					return true
				}
				check = true
			case "file", "env_file", "include", "extends", "label_file", "source":
				check = true
			}
			i++
		}
		if referencesNode(n.Content[i], from, target, check) {
			return true
		}
	}
	return false
}

func bindIncludes(node *yaml.Node, from, target string) bool {
	if node.Kind != yaml.SequenceNode {
		return false
	}
	var mounts compose.ServiceVolumes
	if err := node.Decode(&mounts); err != nil {
		return true // Ambiguous mount syntax must never authorize removal.
	}
	for _, mount := range mounts.Volumes {
		if mount.Type != compose.ServiceVolumeTypeBind || path.IsAbs(mount.Source) {
			continue
		}
		dir := path.Join(path.Dir(from), mount.Source)
		if dir == "." || dir == ".." || strings.HasPrefix(dir, "../") || strings.HasPrefix(target, dir+"/") {
			return true
		}
	}
	return false
}
