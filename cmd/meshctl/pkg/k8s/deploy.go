package k8s

import (
	"context"
	"fmt"
	"io"
	"os"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type Deployer struct {
	client *Client
	writer io.Writer
}

func NewDeployer(client *Client) *Deployer {
	return &Deployer{
		client: client,
		writer: os.Stdout,
	}
}

func (d *Deployer) SetWriter(w io.Writer) {
	d.writer = w
}

func (d *Deployer) Install(opts *InstallOptions) error {
	manifest := GenerateAllResources(opts)

	if opts.Mode == "yaml" {
		yamlData, err := manifest.ToYAML()
		if err != nil {
			return fmt.Errorf("failed to generate YAML: %w", err)
		}
		fmt.Fprint(d.writer, yamlData)
		return nil
	}

	if err := d.createNamespace(manifest.Namespace); err != nil {
		return err
	}

	if err := d.createServiceAccount(manifest.ServiceAccount); err != nil {
		return err
	}

	if err := d.createClusterRole(manifest.ClusterRole); err != nil {
		return err
	}

	if err := d.createClusterRoleBinding(manifest.ClusterRoleBinding); err != nil {
		return err
	}

	if err := d.createConfigMap(manifest.ConfigMap); err != nil {
		return err
	}

	if err := d.createDeployment(manifest.Deployment); err != nil {
		return err
	}

	if err := d.createService(manifest.Service); err != nil {
		return err
	}

	return nil
}

func (d *Deployer) Uninstall(namespace string) error {
	if err := d.deleteService(namespace, "lightmesh-control-plane"); err != nil {
		return err
	}

	if err := d.deleteDeployment(namespace, "lightmesh-control-plane"); err != nil {
		return err
	}

	if err := d.deleteConfigMap(namespace, "lightmesh-config"); err != nil {
		return err
	}

	if err := d.deleteClusterRoleBinding("lightmesh-control-plane"); err != nil {
		return err
	}

	if err := d.deleteClusterRole("lightmesh-control-plane"); err != nil {
		return err
	}

	if err := d.deleteServiceAccount(namespace, "lightmesh-control-plane"); err != nil {
		return err
	}

	if err := d.deleteNamespace(namespace); err != nil {
		return err
	}

	return nil
}

func (d *Deployer) createNamespace(ns *corev1.Namespace) error {
	_, err := d.client.clientset.CoreV1().Namespaces().Create(context.Background(), ns, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			fmt.Fprintf(d.writer, "  Namespace %s already exists, skipping\n", ns.Name)
			return nil
		}
		return fmt.Errorf("failed to create namespace: %w", err)
	}
	fmt.Fprintf(d.writer, "  Created Namespace %s\n", ns.Name)
	return nil
}

func (d *Deployer) createServiceAccount(sa *corev1.ServiceAccount) error {
	_, err := d.client.clientset.CoreV1().ServiceAccounts(sa.Namespace).Create(context.Background(), sa, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			fmt.Fprintf(d.writer, "  ServiceAccount %s/%s already exists, skipping\n", sa.Namespace, sa.Name)
			return nil
		}
		return fmt.Errorf("failed to create service account: %w", err)
	}
	fmt.Fprintf(d.writer, "  Created ServiceAccount %s/%s\n", sa.Namespace, sa.Name)
	return nil
}

func (d *Deployer) createClusterRole(cr *rbacv1.ClusterRole) error {
	_, err := d.client.clientset.RbacV1().ClusterRoles().Create(context.Background(), cr, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			fmt.Fprintf(d.writer, "  ClusterRole %s already exists, skipping\n", cr.Name)
			return nil
		}
		return fmt.Errorf("failed to create cluster role: %w", err)
	}
	fmt.Fprintf(d.writer, "  Created ClusterRole %s\n", cr.Name)
	return nil
}

func (d *Deployer) createClusterRoleBinding(crb *rbacv1.ClusterRoleBinding) error {
	_, err := d.client.clientset.RbacV1().ClusterRoleBindings().Create(context.Background(), crb, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			fmt.Fprintf(d.writer, "  ClusterRoleBinding %s already exists, skipping\n", crb.Name)
			return nil
		}
		return fmt.Errorf("failed to create cluster role binding: %w", err)
	}
	fmt.Fprintf(d.writer, "  Created ClusterRoleBinding %s\n", crb.Name)
	return nil
}

func (d *Deployer) createConfigMap(cm *corev1.ConfigMap) error {
	_, err := d.client.clientset.CoreV1().ConfigMaps(cm.Namespace).Create(context.Background(), cm, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			_, err = d.client.clientset.CoreV1().ConfigMaps(cm.Namespace).Update(context.Background(), cm, metav1.UpdateOptions{})
			if err != nil {
				return fmt.Errorf("failed to update config map: %w", err)
			}
			fmt.Fprintf(d.writer, "  Updated ConfigMap %s/%s\n", cm.Namespace, cm.Name)
			return nil
		}
		return fmt.Errorf("failed to create config map: %w", err)
	}
	fmt.Fprintf(d.writer, "  Created ConfigMap %s/%s\n", cm.Namespace, cm.Name)
	return nil
}

func (d *Deployer) createDeployment(deploy *appsv1.Deployment) error {
	_, err := d.client.clientset.AppsV1().Deployments(deploy.Namespace).Create(context.Background(), deploy, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			existing, err := d.client.clientset.AppsV1().Deployments(deploy.Namespace).Get(context.Background(), deploy.Name, metav1.GetOptions{})
			if err != nil {
				return fmt.Errorf("failed to get existing deployment: %w", err)
			}
			deploy.ResourceVersion = existing.ResourceVersion
			_, err = d.client.clientset.AppsV1().Deployments(deploy.Namespace).Update(context.Background(), deploy, metav1.UpdateOptions{})
			if err != nil {
				return fmt.Errorf("failed to update deployment: %w", err)
			}
			fmt.Fprintf(d.writer, "  Updated Deployment %s/%s\n", deploy.Namespace, deploy.Name)
			return nil
		}
		return fmt.Errorf("failed to create deployment: %w", err)
	}
	fmt.Fprintf(d.writer, "  Created Deployment %s/%s\n", deploy.Namespace, deploy.Name)
	return nil
}

func (d *Deployer) createService(svc *corev1.Service) error {
	_, err := d.client.clientset.CoreV1().Services(svc.Namespace).Create(context.Background(), svc, metav1.CreateOptions{})
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			existing, err := d.client.clientset.CoreV1().Services(svc.Namespace).Get(context.Background(), svc.Name, metav1.GetOptions{})
			if err != nil {
				return fmt.Errorf("failed to get existing service: %w", err)
			}
			svc.ResourceVersion = existing.ResourceVersion
			svc.Spec.ClusterIP = existing.Spec.ClusterIP
			_, err = d.client.clientset.CoreV1().Services(svc.Namespace).Update(context.Background(), svc, metav1.UpdateOptions{})
			if err != nil {
				return fmt.Errorf("failed to update service: %w", err)
			}
			fmt.Fprintf(d.writer, "  Updated Service %s/%s\n", svc.Namespace, svc.Name)
			return nil
		}
		return fmt.Errorf("failed to create service: %w", err)
	}
	fmt.Fprintf(d.writer, "  Created Service %s/%s\n", svc.Namespace, svc.Name)
	return nil
}

func (d *Deployer) deleteNamespace(namespace string) error {
	err := d.client.clientset.CoreV1().Namespaces().Delete(context.Background(), namespace, metav1.DeleteOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			fmt.Fprintf(d.writer, "  Namespace %s not found, skipping\n", namespace)
			return nil
		}
		return fmt.Errorf("failed to delete namespace: %w", err)
	}
	fmt.Fprintf(d.writer, "  Deleted Namespace %s\n", namespace)
	return nil
}

func (d *Deployer) deleteServiceAccount(namespace, name string) error {
	err := d.client.clientset.CoreV1().ServiceAccounts(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			fmt.Fprintf(d.writer, "  ServiceAccount %s/%s not found, skipping\n", namespace, name)
			return nil
		}
		return fmt.Errorf("failed to delete service account: %w", err)
	}
	fmt.Fprintf(d.writer, "  Deleted ServiceAccount %s/%s\n", namespace, name)
	return nil
}

func (d *Deployer) deleteClusterRole(name string) error {
	err := d.client.clientset.RbacV1().ClusterRoles().Delete(context.Background(), name, metav1.DeleteOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			fmt.Fprintf(d.writer, "  ClusterRole %s not found, skipping\n", name)
			return nil
		}
		return fmt.Errorf("failed to delete cluster role: %w", err)
	}
	fmt.Fprintf(d.writer, "  Deleted ClusterRole %s\n", name)
	return nil
}

func (d *Deployer) deleteClusterRoleBinding(name string) error {
	err := d.client.clientset.RbacV1().ClusterRoleBindings().Delete(context.Background(), name, metav1.DeleteOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			fmt.Fprintf(d.writer, "  ClusterRoleBinding %s not found, skipping\n", name)
			return nil
		}
		return fmt.Errorf("failed to delete cluster role binding: %w", err)
	}
	fmt.Fprintf(d.writer, "  Deleted ClusterRoleBinding %s\n", name)
	return nil
}

func (d *Deployer) deleteConfigMap(namespace, name string) error {
	err := d.client.clientset.CoreV1().ConfigMaps(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			fmt.Fprintf(d.writer, "  ConfigMap %s/%s not found, skipping\n", namespace, name)
			return nil
		}
		return fmt.Errorf("failed to delete config map: %w", err)
	}
	fmt.Fprintf(d.writer, "  Deleted ConfigMap %s/%s\n", namespace, name)
	return nil
}

func (d *Deployer) deleteDeployment(namespace, name string) error {
	err := d.client.clientset.AppsV1().Deployments(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			fmt.Fprintf(d.writer, "  Deployment %s/%s not found, skipping\n", namespace, name)
			return nil
		}
		return fmt.Errorf("failed to delete deployment: %w", err)
	}
	fmt.Fprintf(d.writer, "  Deleted Deployment %s/%s\n", namespace, name)
	return nil
}

func (d *Deployer) deleteService(namespace, name string) error {
	err := d.client.clientset.CoreV1().Services(namespace).Delete(context.Background(), name, metav1.DeleteOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			fmt.Fprintf(d.writer, "  Service %s/%s not found, skipping\n", namespace, name)
			return nil
		}
		return fmt.Errorf("failed to delete service: %w", err)
	}
	fmt.Fprintf(d.writer, "  Deleted Service %s/%s\n", namespace, name)
	return nil
}
