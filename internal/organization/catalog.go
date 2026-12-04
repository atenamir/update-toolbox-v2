// Package organization implements data-only, tenant-scoped MariaDB snapshots.
// The V1 predicate catalog is explicit; it must not be inferred from user input.
package organization

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type Rule struct {
	Table     string `json:"table"`
	Predicate string `json:"predicate"`
	Shared    bool   `json:"shared"`
}

var catalog = map[string]Rule{
	"section":                              {Table: "section", Predicate: "organization_id = ?"},
	"post":                                 {Table: "post", Predicate: "organization_id = ?"},
	"user_organization":                    {Table: "user_organization", Predicate: "organization_id = ?"},
	"users_relational":                     {Table: "users_relational", Predicate: "organization_id = ?"},
	"standard":                             {Table: "standard", Predicate: "organization_id = ?"},
	"sub_controls":                         {Table: "sub_controls", Predicate: "organization_id = ?"},
	"active_directories":                   {Table: "active_directories", Predicate: "organization_id = ?"},
	"rm_asset_categorization":              {Table: "rm_asset_categorization", Predicate: "organization_id = ?"},
	"asset_events":                         {Table: "asset_events", Predicate: "organization_id = ?"},
	"asset_settings":                       {Table: "asset_settings", Predicate: "organization_id = ?"},
	"rm_asset_field":                       {Table: "rm_asset_field", Predicate: "organization_id = ?"},
	"asset_categorization_services":        {Table: "asset_categorization_services", Predicate: "organization_id = ?"},
	"rm_asset":                             {Table: "rm_asset", Predicate: "organization_id = ?"},
	"au_audits":                            {Table: "au_audits", Predicate: "organization_id = ?"},
	"audit_accesses":                       {Table: "audit_accesses", Predicate: "organization_id = ?"},
	"check_lists":                          {Table: "check_lists", Predicate: "organization_id = ?"},
	"clasification":                        {Table: "clasification", Predicate: "organization_id = ?"},
	"factor_categories":                    {Table: "factor_categories", Predicate: "organization_id = ?"},
	"gap_periods":                          {Table: "gap_periods", Predicate: "organization_id = ?"},
	"gap_report_histories":                 {Table: "gap_report_histories", Predicate: "organization_id = ?"},
	"gap_accesses":                         {Table: "gap_accesses", Predicate: "organization_id = ?"},
	"organizational_context_degree":        {Table: "organizational_context_degree", Predicate: "organization_id = ?"},
	"gr_organization":                      {Table: "gr_organization", Predicate: "organization_id = ?"},
	"maturity_assessments":                 {Table: "maturity_assessments", Predicate: "organization_id = ?"},
	"maturity_assessment_accesses":         {Table: "maturity_assessment_accesses", Predicate: "organization_id = ?"},
	"maturity_assessment_report_histories": {Table: "maturity_assessment_report_histories", Predicate: "organization_id = ?"},
	"mga_accesses":                         {Table: "mga_accesses", Predicate: "organization_id = ?"},
	"mga_outcome_criteria":                 {Table: "mga_outcome_criteria", Predicate: "organization_id = ?"},
	"mga_threat":                           {Table: "mga_threat", Predicate: "organization_id = ?"},
	"mga_threat_agent_categories":          {Table: "mga_threat_agent_categories", Predicate: "organization_id = ?"},
	"mga_threat_agents":                    {Table: "mga_threat_agents", Predicate: "organization_id = ?"},
	"mm_accesses":                          {Table: "mm_accesses", Predicate: "organization_id = ?"},
	"mm_report_histories":                  {Table: "mm_report_histories", Predicate: "organization_id = ?"},
	"oa_access_controls":                   {Table: "oa_access_controls", Predicate: "organization_id = ?"},
	"oa_indicators":                        {Table: "oa_indicators", Predicate: "organization_id = ?"},
	"oa_security_goals":                    {Table: "oa_security_goals", Predicate: "organization_id = ?"},
	"stakeholder":                          {Table: "stakeholder", Predicate: "organization_id = ?"},
	"report_dashboards":                    {Table: "report_dashboards", Predicate: "organization_id = ?"},
	"report_dashboard_accesses":            {Table: "report_dashboard_accesses", Predicate: "organization_id = ?"},
	"risk_trends":                          {Table: "risk_trends", Predicate: "organization_id = ?"},
	"rm_user_access_fields":                {Table: "rm_user_access_fields", Predicate: "organization_id = ?"},
	"domain":                               {Table: "domain", Predicate: "standard_id IN (SELECT id FROM standard WHERE organization_id = ?)"},
	"request_asset":                        {Table: "request_asset", Predicate: "asset_id IN (SELECT id FROM rm_asset WHERE organization_id = ?)"},
	"governance_tags_sub_control":          {Table: "governance_tags_sub_control", Predicate: "sub_control_id IN (SELECT id FROM sub_controls WHERE organization_id = ?)"},
	"control_sub_control":                  {Table: "control_sub_control", Predicate: "sub_control_id IN (SELECT id FROM sub_controls WHERE organization_id = ?)"},
	"rm_asset_field_categorization":        {Table: "rm_asset_field_categorization", Predicate: "rm_asset_categorization_id IN (SELECT id FROM rm_asset_categorization WHERE organization_id = ?)"},
	"asset_field_items":                    {Table: "asset_field_items", Predicate: "rm_asset_field_id IN (SELECT id FROM rm_asset_field WHERE organization_id = ?)"},
	"rm_asset_history_log":                 {Table: "rm_asset_history_log", Predicate: "asset_id IN (SELECT id FROM rm_asset WHERE organization_id = ?)"},
	"rm_asset_relation_field":              {Table: "rm_asset_relation_field", Predicate: "parent_id IN (SELECT id FROM rm_asset_categorization WHERE organization_id = ?)"},
	"rm_asset_relation_field_relationship": {Table: "rm_asset_relation_field_relationship", Predicate: "child_id IN (SELECT id FROM rm_asset_categorization WHERE organization_id = ?)"},
	"au_audit_check_lists":                 {Table: "au_audit_check_lists", Predicate: "au_audit_id IN (SELECT id FROM au_audits WHERE organization_id = ?)"},
	"au_audit_controls":                    {Table: "au_audit_controls", Predicate: "au_audit_id IN (SELECT id FROM au_audits WHERE organization_id = ?)"},
	"au_auditors":                          {Table: "au_auditors", Predicate: "au_audit_id IN (SELECT id FROM au_audits WHERE organization_id = ?)"},
	"factors":                              {Table: "factors", Predicate: "factor_category_id IN (SELECT id FROM factor_categories WHERE organization_id = ?)"},
	"gap_questions":                        {Table: "gap_questions", Predicate: "gap_project_id IN (SELECT id FROM gap_projects WHERE organization_id = ?)"},
	"gap_results":                          {Table: "gap_results", Predicate: "gap_period_id IN (SELECT id FROM gap_periods WHERE organization_id = ?)"},
	"gap_period_rm_asset":                  {Table: "gap_period_rm_asset", Predicate: "gap_period_id IN (SELECT id FROM gap_periods WHERE organization_id = ?)"},
	"gap_control_issue":                    {Table: "gap_control_issue", Predicate: "gap_period_id IN (SELECT id FROM gap_periods WHERE organization_id = ?)"},
	"maturity_assessment_answers":          {Table: "maturity_assessment_answers", Predicate: "maturity_assessment_id IN (SELECT id FROM maturity_assessments WHERE organization_id = ?)"},
	"mga_items":                            {Table: "mga_items", Predicate: "mga_project_id IN (SELECT id FROM mga_projects WHERE organization_id = ?)"},
	"mga_item_asset":                       {Table: "mga_item_asset", Predicate: "rm_asset_id IN (SELECT id FROM rm_asset WHERE organization_id = ?)"},
	"mga_outcome_criteria_asset":           {Table: "mga_outcome_criteria_asset", Predicate: "rm_asset_id IN (SELECT id FROM rm_asset WHERE organization_id = ?)"},
	"mga_outcome_criteria_threat":          {Table: "mga_outcome_criteria_threat", Predicate: "mga_threat_id IN (SELECT id FROM mga_threat WHERE organization_id = ?)"},
	"mga_question_vulnerabilities":         {Table: "mga_question_vulnerabilities", Predicate: "reference_id IN (SELECT id FROM sub_controls WHERE organization_id = ?)"},
	"mga_threat_mga_threat_agent":          {Table: "mga_threat_mga_threat_agent", Predicate: "mga_threat_id IN (SELECT id FROM mga_threat WHERE organization_id = ?)"},
	"mga_threat_sub_control":               {Table: "mga_threat_sub_control", Predicate: "sub_controls IN (SELECT id FROM sub_controls WHERE organization_id = ?)"},
	"mga_question_threat":                  {Table: "mga_question_threat", Predicate: "mga_threat_id IN (SELECT id FROM mga_threat WHERE organization_id = ?)"},
	"mga_question_consequences":            {Table: "mga_question_consequences", Predicate: "mga_outcome_criteria_id IN (SELECT id FROM mga_outcome_criteria WHERE organization_id = ?)"},
	"mga_question":                         {Table: "mga_question", Predicate: "mga_project_id IN (SELECT id FROM mga_projects WHERE organization_id = ?)"},
	"mga_results":                          {Table: "mga_results", Predicate: "mga_project_id IN (SELECT id FROM mga_projects WHERE organization_id = ?)"},
	"mga_risks":                            {Table: "mga_risks", Predicate: "mga_project_id IN (SELECT id FROM mga_projects WHERE organization_id = ?)"},
	"mga_rtps":                             {Table: "mga_rtps", Predicate: "mga_project_id IN (SELECT id FROM mga_projects WHERE organization_id = ?)"},
	"sd_groups":                            {Table: "sd_groups", Predicate: "sd_project_id IN (SELECT id FROM sd_project WHERE organization_id = ?)"},
	"sd_document":                          {Table: "sd_document", Predicate: "sd_project_id IN (SELECT id FROM sd_project WHERE organization_id = ?)"},
	"sd_user_access":                       {Table: "sd_user_access", Predicate: "sd_project_id IN (SELECT id FROM sd_project WHERE organization_id = ?)"},
	"mm_periods":                           {Table: "mm_periods", Predicate: "mm_project_id IN (SELECT id FROM mm_projects WHERE organization_id = ?)"},
	"mm_questions":                         {Table: "mm_questions", Predicate: "mm_project_id IN (SELECT id FROM mm_projects WHERE organization_id = ?)"},
	"oa_indicator_measurements":            {Table: "oa_indicator_measurements", Predicate: "oa_indicator_id IN (SELECT id FROM oa_indicators WHERE organization_id = ?)"},
	"oa_indicator_requests":                {Table: "oa_indicator_requests", Predicate: "oa_indicator_id IN (SELECT id FROM oa_indicators WHERE organization_id = ?)"},
	"oa_indicator_securities":              {Table: "oa_indicator_securities", Predicate: "oa_indicator_id IN (SELECT id FROM oa_indicators WHERE organization_id = ?)"},
	"oa_indicator_system_types":            {Table: "oa_indicator_system_types", Predicate: "oa_indicator_id IN (SELECT id FROM oa_indicators WHERE organization_id = ?)"},
	"oa_indicator_types":                   {Table: "oa_indicator_types", Predicate: "oa_indicator_id IN (SELECT id FROM oa_indicators WHERE organization_id = ?)"},
	"oa_indicator_tags":                    {Table: "oa_indicator_tags", Predicate: "oa_indicator_id IN (SELECT id FROM oa_indicators WHERE organization_id = ?)"},
	"oa_index_measurement_methods":         {Table: "oa_index_measurement_methods", Predicate: "oa_indicator_id IN (SELECT id FROM oa_indicators WHERE organization_id = ?)"},
	"oa_security_action_plans":             {Table: "oa_security_action_plans", Predicate: "oa_security_goal_id IN (SELECT id FROM oa_security_goals WHERE organization_id = ?)"},
	"oa_indicator_actions":                 {Table: "oa_indicator_actions", Predicate: "oa_indicator_id IN (SELECT id FROM oa_indicators WHERE organization_id = ?)"},
	"oa_goal_gr_organizations":             {Table: "oa_goal_gr_organizations", Predicate: "oa_security_goal_id IN (SELECT id FROM oa_security_goals WHERE organization_id = ?)"},
	"report_charts":                        {Table: "report_charts", Predicate: "report_dashboard_id IN (SELECT id FROM report_dashboards WHERE organization_id = ?)"},
	"rules_requirements_stakeholder":       {Table: "rules_requirements_stakeholder", Predicate: "stakeholder_id IN (SELECT id FROM stakeholder WHERE organization_id = ?)"},
	"asset_analysis":                       {Table: "asset_analysis", Predicate: "rm_asset_id IN (SELECT id FROM rm_asset WHERE organization_id = ?)"},
	"users":                                {Table: "users", Predicate: "id IN (SELECT user_id FROM users_relational WHERE organization_id = ?)", Shared: true},
	"users_info":                           {Table: "users_info", Predicate: "id IN (SELECT user_id FROM users_relational WHERE organization_id = ?)", Shared: true},
	"user_passwords":                       {Table: "user_passwords", Predicate: "user_id IN (SELECT user_id FROM users_relational WHERE organization_id = ?)", Shared: true},
	"role_user":                            {Table: "role_user", Predicate: "user_id IN (SELECT user_id FROM users_relational WHERE organization_id = ?)", Shared: true},
	"control":                              {Table: "control", Predicate: "domain_id IN (SELECT d.id FROM domain d JOIN standard s ON d.standard_id = s.id WHERE s.organization_id = ?)", Shared: false},
	"issues":                               {Table: "issues", Predicate: "requester_id IN (SELECT user_id FROM users_relational WHERE organization_id = ?)", Shared: true},
	"requests":                             {Table: "requests", Predicate: "id IN (SELECT i.type_id FROM issues i JOIN users_relational ur ON i.requester_id = ur.user_id WHERE ur.organization_id = ?)", Shared: true},
	"mga_item_histories":                   {Table: "mga_item_histories", Predicate: "mga_item_id IN (SELECT i.id FROM mga_items i JOIN mga_projects p ON i.mga_project_id = p.id WHERE p.organization_id = ?)", Shared: false},
	"mga_choices":                          {Table: "mga_choices", Predicate: "mga_question_id IN (SELECT q.id FROM mga_question q JOIN mga_projects p ON q.mga_project_id = p.id WHERE p.organization_id = ?)", Shared: false},
	"sd_document_state":                    {Table: "sd_document_state", Predicate: "sd_document_id IN (SELECT d.id FROM sd_document d JOIN sd_project p ON d.sd_project_id = p.id WHERE p.organization_id = ?)", Shared: false},
	"sd_document_versions":                 {Table: "sd_document_versions", Predicate: "sd_document_id IN (SELECT d.id FROM sd_document d JOIN sd_project p ON d.sd_project_id = p.id WHERE p.organization_id = ?)", Shared: false},
	"mga_rtp_document":                     {Table: "mga_rtp_document", Predicate: "sd_document_id IN (SELECT d.id FROM sd_document d JOIN sd_project p ON d.sd_project_id = p.id WHERE p.organization_id = ?)", Shared: false},
	"mm_results":                           {Table: "mm_results", Predicate: "mm_period_id IN (SELECT pe.id FROM mm_periods pe JOIN mm_projects pr ON pe.mm_project_id = pr.id WHERE pr.organization_id = ?)", Shared: false},
	"oa_actions":                           {Table: "oa_actions", Predicate: "oa_security_action_plan_id IN (SELECT ap.id FROM oa_security_action_plans ap JOIN oa_security_goals g ON ap.oa_security_goal_id = g.id WHERE g.organization_id = ?)", Shared: false},
	"oa_action_tags":                       {Table: "oa_action_tags", Predicate: "oa_action_id IN (SELECT a.id FROM oa_actions a JOIN oa_security_action_plans ap ON a.oa_security_action_plan_id = ap.id JOIN oa_security_goals g ON ap.oa_security_goal_id = g.id WHERE g.organization_id = ?)", Shared: false},
	"soa_descriptions":                     {Table: "soa_descriptions", Predicate: "(EXISTS (SELECT 1 FROM sub_controls sc WHERE soa_descriptions.descriptionable_id = sc.id AND soa_descriptions.descriptionable_type = CONCAT('App',CHAR(92),'Model',CHAR(92),'SubControl') AND sc.organization_id = ?) OR EXISTS (SELECT 1 FROM control c JOIN domain d ON c.domain_id = d.id JOIN standard s ON d.standard_id = s.id WHERE soa_descriptions.descriptionable_id = c.id AND soa_descriptions.descriptionable_type = CONCAT('App',CHAR(92),'Model',CHAR(92),'Control') AND s.organization_id = ?))", Shared: false},
	"governance_tags_mga_item":             {Table: "governance_tags_mga_item", Predicate: "mga_item_id IN (SELECT i.id FROM mga_items i JOIN mga_projects p ON i.mga_project_id = p.id WHERE p.organization_id = ?)", Shared: false},
	"rules_requirements":                   {Table: "rules_requirements", Predicate: "EXISTS (SELECT 1 FROM rules_requirements_stakeholder rrs JOIN stakeholder s ON rrs.stakeholder_id = s.id WHERE rules_requirements.id = rrs.rules_requirements_id AND s.organization_id = ?)", Shared: true},
	"activity_log":                         {Table: "activity_log", Predicate: "(EXISTS (SELECT 1 FROM issues i JOIN users_relational ur ON i.requester_id = ur.user_id WHERE activity_log.subject_id = i.id AND activity_log.subject_type = CONCAT('App',CHAR(92),'Issue') AND ur.organization_id = ?) OR EXISTS (SELECT 1 FROM requests r JOIN issues i ON i.type_id = r.id JOIN users_relational ur ON i.requester_id = ur.user_id WHERE activity_log.subject_id = r.id AND activity_log.subject_type = CONCAT('App',CHAR(92),'Request') AND ur.organization_id = ?))", Shared: true},
	"audits":                               {Table: "audits", Predicate: "EXISTS (SELECT 1 FROM mga_risks r JOIN mga_projects p ON r.mga_project_id = p.id WHERE audits.auditable_id = r.id AND audits.auditable_type = CONCAT('App',CHAR(92),'Model',CHAR(92),'MgaRisk') AND p.organization_id = ?)", Shared: false},
	"asset_analysis_question_answers":      {Table: "asset_analysis_question_answers", Predicate: "asset_analysis_id IN (SELECT aa.id FROM asset_analysis aa JOIN rm_asset a ON aa.rm_asset_id = a.id WHERE a.organization_id = ?)", Shared: false},
}

func Catalog() []Rule {
	rules := make([]Rule, 0, len(catalog))
	for _, r := range catalog {
		rules = append(rules, r)
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].Table < rules[j].Table })
	return rules
}

func Select(tables, mutable []string) ([]Rule, map[string]bool, error) {
	if len(tables) == 0 {
		return nil, nil, errors.New("explicit V1 table scope required")
	}
	seen := map[string]bool{}
	rules := make([]Rule, 0, len(tables))
	for _, name := range tables {
		r, ok := catalog[name]
		if !ok || seen[name] {
			return nil, nil, fmt.Errorf("unknown or duplicate V1 table %q", name)
		}
		seen[name] = true
		rules = append(rules, r)
	}
	write := map[string]bool{}
	for _, name := range mutable {
		if !seen[name] || write[name] || catalog[name].Shared {
			return nil, nil, fmt.Errorf("unapproved, duplicate or shared restore table %q", name)
		}
		write[name] = true
	}
	return rules, write, nil
}

var numericID = regexp.MustCompile("^[1-9][0-9]{0,18}$")

func ParseID(value string) (uint64, error) {
	if !numericID.MatchString(value) {
		return 0, errors.New("organization_id must be one positive numeric ID")
	}
	return strconv.ParseUint(value, 10, 64)
}

func argsFor(r Rule, id uint64) []any {
	out := make([]any, strings.Count(r.Predicate, "?"))
	for i := range out {
		out[i] = id
	}
	return out
}

func quote(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }
