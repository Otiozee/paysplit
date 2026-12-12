// Package model holds the persisted domain types. Timestamps are Unix
// milliseconds; monetary amounts are integer minor units.
package model

// Roles.
const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

// KYC statuses (normalised across providers).
const (
	KYCNotStarted             = "not_started"
	KYCInProgress             = "in_progress"
	KYCPendingReview          = "pending_review"
	KYCActionRequired         = "action_required"
	KYCApproved               = "approved"
	KYCRejected               = "rejected"
	KYCReVerificationRequired = "re_verification_required"
)

// Salary account / payment / transfer / execution statuses.
const (
	StatusPending            = "pending"
	StatusProcessing         = "processing"
	StatusConfirmed          = "confirmed"
	StatusActive             = "active"
	StatusFailed             = "failed"
	StatusSuccessful         = "successful"
	StatusPartiallyCompleted = "partially_completed"
	StatusReversed           = "reversed"
	StatusSkipped            = "skipped"
	StatusPaused             = "paused"
	StatusDraft              = "draft"
	StatusArchived           = "archived"
	StatusClosed             = "closed"
)

// Transaction types.
const (
	TxSalaryReceipt       = "salary_receipt"
	TxWalletAllocation    = "wallet_allocation"
	TxBeneficiaryTransfer = "beneficiary_transfer"
	TxWalletToSalary      = "wallet_to_salary"
	TxTransferReversal    = "transfer_reversal"
	TxSalaryRefund        = "salary_refund"
	TxFee                 = "fee"
)

// Allocation methods and destinations.
const (
	MethodFixed      = "fixed"
	MethodPercentage = "percentage"
	DestWallet       = "wallet"
	DestBeneficiary  = "beneficiary"
)

// Ledger account codes are derived, stable and unique per owner.
const (
	AccountProviderClearing   = "platform:provider_clearing"
	AccountBeneficiaryPayable = "platform:beneficiary_payable"
	AccountFeeExpense         = "platform:fee_expense"
	AccountFeeIncome          = "platform:fee_income"
)

type User struct {
	ID                    string `json:"id"`
	FirstName             string `json:"firstName"`
	LastName              string `json:"lastName"`
	Email                 string `json:"email"`
	PasswordHash          string `json:"-"`
	Role                  string `json:"role"`
	Country               string `json:"country"`
	Phone                 string `json:"phone"`
	EmailVerifiedAt       *int64 `json:"emailVerifiedAt"`
	KYCStatus             string `json:"kycStatus"`
	ExpectedSalaryDay     *int   `json:"expectedSalaryDay"`
	EmailNotifications    bool   `json:"emailNotifications"`
	SecurityNotifications bool   `json:"securityNotifications"`
	Status                string `json:"status"`
	CreatedAt             int64  `json:"createdAt"`
	UpdatedAt             int64  `json:"updatedAt"`
}

func (u *User) EmailVerified() bool { return u.EmailVerifiedAt != nil }
func (u *User) IsAdmin() bool       { return u.Role == RoleAdmin }
func (u *User) FullName() string    { return u.FirstName + " " + u.LastName }

type Session struct {
	ID        string `json:"id"`
	UserID    string `json:"userId"`
	TokenHash string `json:"-"`
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	RevokedAt *int64 `json:"revokedAt,omitempty"`
}

type EmailToken struct {
	ID        string `json:"-"`
	UserID    string `json:"-"`
	Kind      string `json:"-"`
	TokenHash string `json:"-"`
	ExpiresAt int64  `json:"-"`
	UsedAt    *int64 `json:"-"`
	CreatedAt int64  `json:"-"`
}

type KYCVerification struct {
	ID             string `json:"id"`
	UserID         string `json:"-"`
	Provider       string `json:"provider"`
	ProviderRef    string `json:"-"`
	IDType         string `json:"idType"`
	IDLast4        string `json:"idLast4"`
	IDCiphertext   string `json:"-"`
	Status         string `json:"status"`
	LivenessStatus string `json:"livenessStatus"`
	Reason         string `json:"reason,omitempty"`
	NextStep       string `json:"nextStep"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
}

type SalaryAccount struct {
	ID            string `json:"id"`
	UserID        string `json:"-"`
	Provider      string `json:"provider"`
	ProviderRef   string `json:"-"`
	Status        string `json:"status"`
	Currency      string `json:"currency"`
	AccountNumber string `json:"accountNumber"`
	AccountName   string `json:"accountName"`
	BankName      string `json:"bankName"`
	BankCode      string `json:"bankCode"`
	FailureReason string `json:"failureReason,omitempty"`
	CreatedAt     int64  `json:"createdAt"`
	UpdatedAt     int64  `json:"updatedAt"`
}

type Wallet struct {
	ID           string `json:"id"`
	UserID       string `json:"-"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	TargetAmount *int64 `json:"targetAmount"`
	Description  string `json:"description"`
	Status       string `json:"status"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
}

type Beneficiary struct {
	ID            string `json:"id"`
	UserID        string `json:"-"`
	Name          string `json:"name"`
	Category      string `json:"category"`
	BankCode      string `json:"bankCode"`
	BankName      string `json:"bankName"`
	AccountNumber string `json:"accountNumber"`
	AccountName   string `json:"accountName"`
	Narration     string `json:"narration"`
	Status        string `json:"status"`
	CreatedAt     int64  `json:"createdAt"`
	UpdatedAt     int64  `json:"updatedAt"`
}

type SplitRule struct {
	ID               string `json:"id"`
	UserID           string `json:"-"`
	Name             string `json:"name"`
	DestinationType  string `json:"destinationType"`
	DestinationID    string `json:"destinationId"`
	AllocationMethod string `json:"allocationMethod"`
	FixedAmount      *int64 `json:"fixedAmount"`
	PercentageBPS    *int64 `json:"percentageBps"`
	Priority         int    `json:"priority"`
	Status           string `json:"status"`
	CreatedAt        int64  `json:"createdAt"`
	UpdatedAt        int64  `json:"updatedAt"`
}

type SalaryPayment struct {
	ID              string `json:"id"`
	UserID          string `json:"userId"`
	SalaryAccountID string `json:"salaryAccountId"`
	Provider        string `json:"provider"`
	ProviderRef     string `json:"providerRef"`
	IdempotencyKey  string `json:"-"`
	Amount          int64  `json:"amount"`
	AmountPaid      int64  `json:"amountPaid"`
	Fee             int64  `json:"fee"`
	Currency        string `json:"currency"`
	Status          string `json:"status"`
	Source          string `json:"source"`
	AdminRunID      string `json:"adminRunId,omitempty"`
	SenderName      string `json:"senderName"`
	PaidAt          *int64 `json:"paidAt,omitempty"`
	CreatedAt       int64  `json:"createdAt"`
	UpdatedAt       int64  `json:"updatedAt"`
}

type SplitExecution struct {
	ID              string `json:"id"`
	UserID          string `json:"userId"`
	SalaryPaymentID string `json:"salaryPaymentId"`
	Trigger         string `json:"trigger"`
	Status          string `json:"status"`
	BaseAmount      int64  `json:"baseAmount"`
	TotalRequested  int64  `json:"totalRequested"`
	TotalAllocated  int64  `json:"totalAllocated"`
	Remainder       int64  `json:"remainder"`
	Currency        string `json:"currency"`
	AdminRunID      string `json:"adminRunId,omitempty"`
	IdempotencyKey  string `json:"-"`
	Reason          string `json:"reason,omitempty"`
	CreatedAt       int64  `json:"createdAt"`
	CompletedAt     *int64 `json:"completedAt,omitempty"`
}

type SplitExecutionItem struct {
	ID               string `json:"id"`
	ExecutionID      string `json:"executionId"`
	RuleID           string `json:"ruleId"`
	RuleName         string `json:"ruleName"`
	DestinationType  string `json:"destinationType"`
	DestinationID    string `json:"destinationId"`
	DestinationName  string `json:"destinationName"`
	AllocationMethod string `json:"allocationMethod"`
	RequestedAmount  int64  `json:"requestedAmount"`
	AvailableAmount  int64  `json:"availableAmount"`
	AllocatedAmount  int64  `json:"allocatedAmount"`
	Priority         int    `json:"priority"`
	Status           string `json:"status"`
	SkipReason       string `json:"skipReason,omitempty"`
	TransactionID    string `json:"transactionId,omitempty"`
	ProviderRef      string `json:"providerRef,omitempty"`
	CreatedAt        int64  `json:"createdAt"`
}

type LedgerAccount struct {
	ID        string `json:"id"`
	Code      string `json:"code"`
	Type      string `json:"type"`
	OwnerType string `json:"ownerType"`
	OwnerID   string `json:"ownerId"`
	Currency  string `json:"currency"`
	CreatedAt int64  `json:"createdAt"`
}

type Transaction struct {
	ID                    string `json:"id"`
	Reference             string `json:"reference"`
	UserID                string `json:"userId"`
	Type                  string `json:"type"`
	Status                string `json:"status"`
	Amount                int64  `json:"amount"`
	Fee                   int64  `json:"fee"`
	Currency              string `json:"currency"`
	Source                string `json:"source"`
	Destination           string `json:"destination"`
	DestinationType       string `json:"destinationType"`
	DestinationID         string `json:"destinationId"`
	Description           string `json:"description"`
	Provider              string `json:"provider"`
	ProviderRef           string `json:"providerRef"`
	SalaryPaymentID       string `json:"salaryPaymentId,omitempty"`
	ExecutionID           string `json:"executionId,omitempty"`
	ExecutionItemID       string `json:"executionItemId,omitempty"`
	ReversedTransactionID string `json:"reversedTransactionId,omitempty"`
	IdempotencyKey        string `json:"-"`
	Metadata              string `json:"-"`
	CreatedAt             int64  `json:"createdAt"`
	UpdatedAt             int64  `json:"updatedAt"`
	CompletedAt           *int64 `json:"completedAt,omitempty"`
}

type LedgerEntry struct {
	ID            string `json:"id"`
	TransactionID string `json:"transactionId"`
	AccountID     string `json:"accountId"`
	AccountCode   string `json:"accountCode"`
	Direction     string `json:"direction"`
	Amount        int64  `json:"amount"`
	Currency      string `json:"currency"`
	CreatedAt     int64  `json:"createdAt"`
}

type Transfer struct {
	ID                     string `json:"id"`
	UserID                 string `json:"userId"`
	BeneficiaryID          string `json:"beneficiaryId"`
	ExecutionID            string `json:"executionId"`
	ExecutionItemID        string `json:"executionItemId"`
	TransactionID          string `json:"transactionId"`
	Provider               string `json:"provider"`
	ProviderRef            string `json:"providerRef"`
	IdempotencyKey         string `json:"-"`
	Amount                 int64  `json:"amount"`
	Fee                    int64  `json:"fee"`
	Currency               string `json:"currency"`
	Status                 string `json:"status"`
	RecipientBankCode      string `json:"recipientBankCode"`
	RecipientBankName      string `json:"recipientBankName"`
	RecipientAccountNumber string `json:"recipientAccountNumber"`
	RecipientAccountName   string `json:"recipientAccountName"`
	Narration              string `json:"narration"`
	FailureReason          string `json:"failureReason,omitempty"`
	Attempts               int    `json:"attempts"`
	LastAttemptAt          *int64 `json:"lastAttemptAt,omitempty"`
	ProviderPayload        string `json:"-"`
	CreatedAt              int64  `json:"createdAt"`
	UpdatedAt              int64  `json:"updatedAt"`
	CompletedAt            *int64 `json:"completedAt,omitempty"`
}

type AdminRun struct {
	ID              string `json:"id"`
	AdminID         string `json:"adminId"`
	UserID          string `json:"userId"`
	SalaryPaymentID string `json:"salaryPaymentId,omitempty"`
	ExecutionID     string `json:"executionId,omitempty"`
	Amount          int64  `json:"amount"`
	Trigger         string `json:"trigger"`
	Provider        string `json:"provider"`
	ProviderRef     string `json:"providerRef"`
	Status          string `json:"status"`
	Result          string `json:"result,omitempty"`
	CreatedAt       int64  `json:"createdAt"`
	UpdatedAt       int64  `json:"updatedAt"`
}

type Notification struct {
	ID        string `json:"id"`
	UserID    string `json:"-"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Channel   string `json:"channel"`
	ReadAt    *int64 `json:"readAt,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

type AuditLog struct {
	ID           string `json:"id"`
	ActorID      string `json:"actorId"`
	ActorRole    string `json:"actorRole"`
	Action       string `json:"action"`
	ResourceType string `json:"resourceType"`
	ResourceID   string `json:"resourceId"`
	IP           string `json:"ip"`
	Metadata     string `json:"metadata,omitempty"`
	CreatedAt    int64  `json:"createdAt"`
}

type WebhookEvent struct {
	ID          string `json:"id"`
	Provider    string `json:"provider"`
	Type        string `json:"type"`
	Payload     string `json:"-"`
	ProcessedAt *int64 `json:"processedAt,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
}
