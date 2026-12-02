package activecollab

import (
	"context"
	"fmt"
	"html"
	"log"
	"strings"
	"time"
)

// projectSyncInterval is how often the membership list is compared with the known
// topics. Joining a project usually also produces a NewProjectNotification, which
// creates the topic at once through topicForNotification; the periodic sync is the
// safety net for joins that produce no notification.
const projectSyncInterval = 5 * time.Minute

const maxTopicNameRunes = 128

// syncProjects creates a topic for every project the user belongs to that has none yet.
func (s *Service) syncProjects(ctx context.Context) {
	if time.Since(s.lastProjectSync) < projectSyncInterval {
		return
	}

	projects, err := s.client.GetProjects(ctx)
	if err != nil {
		log.Printf("[ActiveCollab] Project sync failed: %v", err)
		return
	}
	s.lastProjectSync = time.Now()

	for _, p := range projects {
		if _, err := s.ensureTopic(p); err != nil {
			log.Printf("[ActiveCollab] Cannot create topic for project #%d (%s): %v", p.ID, p.Name, err)
		}
	}
}

// ensureTopic returns the thread bound to the project, creating the topic first when needed.
func (s *Service) ensureTopic(p Project) (int64, error) {
	threadID, ok, err := s.db.GetProjectTopic(p.ID)
	if err != nil {
		return 0, err
	}
	if ok {
		return threadID, nil
	}

	threadID, err = s.tg.CreateForumTopic(topicName(p))
	if err != nil {
		return 0, err
	}
	if err := s.db.SaveProjectTopic(p.ID, p.Name, threadID); err != nil {
		return 0, err
	}
	log.Printf("[ActiveCollab] Created topic %d for project #%d (%s)", threadID, p.ID, p.Name)

	url := s.baseURL
	if p.URLPath != "" {
		url = s.baseURL + p.URLPath
	}
	_, _ = s.tg.SendMessageToThread(threadID, 0, fmt.Sprintf(
		"<b>%s</b>\n\nNotifikasi project ini masuk ke topik ini.\n\n<a href=\"%s\">Buka di ActiveCollab</a>",
		html.EscapeString(p.Name), url,
	))
	time.Sleep(time.Second)
	return threadID, nil
}

func topicName(p Project) string {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = fmt.Sprintf("Project #%d", p.ID)
	}
	if r := []rune(name); len(r) > maxTopicNameRunes {
		name = string(r[:maxTopicNameRunes])
	}
	return name
}

// projectOf resolves the project a notification belongs to. The second result is false
// when the notification cannot be tied to one.
func projectOf(n Notification, related RelatedEntities) (Project, bool) {
	var id int64
	switch n.ParentType {
	case "Project":
		id = n.ParentID
	case "Task":
		task, ok := related.Task[fmt.Sprint(n.ParentID)]
		if !ok || task.ProjectID == 0 {
			return Project{}, false
		}
		id = task.ProjectID
	default:
		return Project{}, false
	}

	if p, ok := related.Project[fmt.Sprint(id)]; ok {
		if p.ID == 0 {
			p.ID = id
		}
		return p, true
	}
	return Project{ID: id}, true
}

// threadFor returns the topic a notification should be posted to; zero means General.
func (s *Service) threadFor(n Notification, related RelatedEntities) int64 {
	p, ok := projectOf(n, related)
	if !ok {
		return 0
	}
	threadID, err := s.ensureTopic(p)
	if err != nil {
		log.Printf("[ActiveCollab] No topic for project #%d, posting to General: %v", p.ID, err)
		return 0
	}
	return threadID
}

// sendToThread posts to a project topic and returns the thread actually used with the sent
// message id. A topic deleted in Telegram is forgotten so the next event recreates it, and
// this message falls back to General.
func (s *Service) sendToThread(threadID int64, projectID int64, msg string) (usedThread, msgID int64, err error) {
	msgID, err = s.tg.SendMessageToThread(threadID, 0, msg)
	if err != nil && threadID != 0 && strings.Contains(err.Error(), "message thread not found") {
		log.Printf("[ActiveCollab] Topic %d for project #%d is gone, forgetting it", threadID, projectID)
		_ = s.db.DeleteProjectTopic(projectID)
		msgID, err = s.tg.SendMessageToThread(0, 0, msg)
		return 0, msgID, err
	}
	return threadID, msgID, err
}
