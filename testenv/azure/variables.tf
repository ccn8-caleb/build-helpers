variable "name" {
  description = "Prefix for every resource's name, and the value of the bh-e2e tag that marks them."
  type        = string
  default     = "bh-e2e"
}

variable "location" {
  description = "Azure region to create everything in."
  type        = string
  default     = "eastus"
}

variable "subscription_id" {
  description = "Subscription to use. Null takes it from ARM_SUBSCRIPTION_ID or the az CLI's current subscription."
  type        = string
  default     = null
}

variable "image_name" {
  description = "The image bh pushes and deploys (DEST_IMAGE); also the container apps' and containers' names."
  type        = string
  default     = "bh-e2e-app"
}

variable "enable_aca" {
  description = "Create the Container Apps environment and apps (cheap: consumption billing, the pre-environment scales to zero)."
  type        = bool
  default     = true
}

variable "enable_aks" {
  description = "Create the AKS cluster (free control plane tier; you pay for the node VM; ~10 minutes to create)."
  type        = bool
  default     = true
}

variable "aks_node_vm_size" {
  description = "VM size of the single AKS node. System node pools need at least 2 vCPUs and 4 GiB. Which sizes a subscription can use varies by region and quota: check with az vm list-skus and az vm list-usage."
  type        = string
  default     = "Standard_D2s_v4"
}

variable "aks_entra_auth" {
  description = "Use Microsoft Entra ID sign-in with Azure RBAC (no local accounts), so bh's kubelogin conversion is exercised. The identity running terraform is made cluster admin."
  type        = bool
  default     = true
}

variable "env_tag" {
  description = "Value of the env tag on every resource (Kintsugi's tf-required-tags policy asks for env, owner and managed-by)."
  type        = string
  default     = "e2e"
}

variable "owner_tag" {
  description = "Value of the owner tag on every resource."
  type        = string
  default     = "ccn8-caleb"
}
